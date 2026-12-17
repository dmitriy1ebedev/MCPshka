package artifactdelivery

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/artifacts"
	"mcpshka/internal/audit"
	"mcpshka/internal/authn"
	"mcpshka/internal/failure"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/adminops"
)

type Runtime struct {
	config   artifacts.OwnerArtifactProvision
	store    *artifacts.PublicationStore
	delivery *artifacts.OwnerDelivery
	ready    atomic.Bool
}

// PortalHandler serves only the configured owner's audience. The caller must
// authenticate the owner via the passkey portal before each request.
func (a *Runtime) PortalHandler() http.Handler {
	return a.store.DownloadHandler(func(*http.Request) (string, bool) {
		return a.config.Audience, a.ready.Load()
	})
}

type ownerPublicationStatusInput struct {
	OperationID string `json:"operation_id,omitempty"`
	Key         string `json:"idempotency_key,omitempty"`
	Verify      bool   `json:"verify,omitempty"`
}
type ownerPublicationRevokeInput struct {
	OperationID string `json:"operation_id"`
	Session     string `json:"admin_session_id"`
	Key         string `json:"idempotency_key"`
}

func (a *Runtime) owner(ctx context.Context) (string, error) {
	if a == nil {
		return "", unavailable()
	}
	actor, ok := authn.IdentityFromContext(ctx)
	if !ok || actor.ID != a.config.Principal {
		return "", failure.Rejected("ARTIFACT_OWNER_REQUIRED", "artifact_publish", "registered artifact owner required", nil)
	}
	return actor.ID, nil
}
func (a *Runtime) authorizer(c Deps, source *artifacts.Manager) artifacts.AuthorizePublication {
	write := c.Leases.ProjectWrite(c.Manager, c.WorkflowGuard)
	return func(ctx context.Context, in artifacts.PublishSelection, stage func(artifacts.PublicationGrant) error) error {
		owner, err := a.owner(ctx)
		if err != nil {
			return failure.BeforeDispatch(err)
		}
		if !a.ready.Load() {
			return failure.Rejected("ARTIFACT_INGRESS_UNAVAILABLE", "artifact_publish", "private artifact ingress is not ready", nil)
		}
		if err = adminops.RequireActive(ctx, in.AdminSession); err != nil {
			return failure.BeforeDispatch(err)
		}
		if len(in.ImportIDs) > 0 {
			files, err := a.config.ResolveApprovedImports(in.ImportIDs, time.Now(), time.Duration(in.TTLSeconds)*time.Second)
			if err != nil {
				return failure.BeforeDispatch(err)
			}
			return stage(artifacts.PublicationGrant{Principal: owner, TailnetAudience: a.config.Audience, Files: files})
		}
		current, held := c.Leases.HeldByCaller(ctx, in.Repository)
		if !held || subtle.ConstantTimeCompare([]byte(current.Token), []byte(in.LeaseToken)) != 1 {
			return failure.Rejected("ARTIFACT_PROJECT_LEASE_REQUIRED", "artifact_publish", "acquire your scoped project write lease before publishing", nil)
		}
		return write(ctx, []string{in.Repository}, in.LeaseToken, func(_ string) error {
			files, err := source.ResolvePublicationInputs(ctx, in)
			if err != nil {
				return failure.BeforeDispatch(err)
			}
			return stage(artifacts.PublicationGrant{Principal: owner, TailnetAudience: a.config.Audience, Files: files})
		})
	}
}

// Start is optional. No manifest means no listener and
// the registered tools fail closed without side effects. The externally approved Serve topology is never
// created or edited in-process; a failed optional endpoint won't stop MCP.
type Deps struct {
	Manager       *jobs.Manager
	Leases        *projectlease.Service
	WorkflowGuard func(string, string) error
}

func Start(ctx context.Context, c Deps, source *artifacts.Manager) (*Runtime, func()) {
	stop := func() {}
	logFailure := func(label string) {
		_ = c.Manager.AuditLogger().Log(audit.Event{Type: "owner_artifacts", Result: label})
	}
	cfg, enabled, err := artifacts.LoadOwnerArtifactProvision()
	if err != nil {
		logFailure("provision rejected")
		return nil, stop
	}
	if !enabled {
		return nil, stop
	}
	st, err := artifacts.OpenPublicationStore(cfg.StoreDir, artifacts.PublicationLimits{MaxBytes: 2 << 30, MaxRecords: 4096})
	if err != nil {
		logFailure("store refused")
		return nil, stop
	}
	v, err := artifacts.NewPublicationVerifier(cfg.Origin)
	if err != nil {
		st.Close()
		logFailure("origin refused")
		return nil, stop
	}
	a := &Runtime{config: cfg, store: st}
	a.delivery, err = artifacts.NewOwnerDelivery(st, v, a.authorizer(c, source))
	if err != nil {
		st.Close()
		logFailure("delivery initialization refused")
		return nil, stop
	}
	listener, srv, err := artifacts.NewOwnerArtifactListener(st, v, cfg.SocketDir, cfg.Audience)
	if err != nil {
		st.Close()
		logFailure("private Unix listener refused")
		return nil, stop
	}
	a.ready.Store(true)
	remoteStopped := make(chan struct{})
	go func() {
		defer close(remoteStopped)
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logFailure("private Unix listener stopped")
		}
		a.ready.Store(false)
	}()
	child, cancel := context.WithCancel(ctx)
	gcDone := make(chan struct{})
	go func() {
		defer close(gcDone)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-child.Done():
				return
			case <-ticker.C:
				if err := st.Sweep(); err != nil {
					logFailure("publication cleanup held")
				}
			}
		}
	}()
	return a, func() {
		a.ready.Store(false)
		cancel()
		deadline, timeout := context.WithTimeout(context.Background(), 3*time.Second)
		defer timeout()
		if err := srv.Shutdown(deadline); err != nil {
			_ = srv.Close()
		}
		<-remoteStopped
		select {
		case <-gcDone:
			_ = st.Close()
		case <-deadline.Done():
			logFailure("publication cleanup still draining")
		}
	}
}

func unavailable() error {
	return failure.Rejected("ARTIFACT_INGRESS_UNAVAILABLE", "artifact_publish", "private artifact ingress is not provisioned", nil)
}

// Register exposes stable schemas even before provisioning. All handlers fail
// closed then, so documentation and discovery do not advertise dead names.
func Register(add func(tooldef.Def), a *Runtime) {
	closed, no, yes := false, false, true
	add(tooldef.New(&mcp.Tool{Name: "artifact_publication_status", Description: "Owner-only receipt for an artifact operation by operation_id or original idempotency_key. Optionally recheck private HTTPS; never repeats publication.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ownerPublicationStatusInput) (*mcp.CallToolResult, artifacts.OwnerDeliveryResult, error) {
			owner, e := a.owner(ctx)
			if e != nil {
				return nil, artifacts.OwnerDeliveryResult{}, e
			}
			out, e := a.delivery.Status(ctx, owner, in.OperationID, in.Key, in.Verify)
			return nil, out, e
		}))
	add(tooldef.New(&mcp.Tool{Name: "artifact_publish", Description: "Owner Face ID: publish exact manifest-approved import IDs or verified package exports with your project lease to provisioned private Tailscale, optionally as ZIP. Returns links only after full HTTPS proof.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &no, OpenWorldHint: &closed}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in artifacts.PublishSelection) (*mcp.CallToolResult, artifacts.OwnerDeliveryResult, error) {
			if a == nil {
				return nil, artifacts.OwnerDeliveryResult{}, unavailable()
			}
			out, e := a.delivery.Publish(ctx, in)
			return nil, out, e
		}))
	add(tooldef.New(&mcp.Tool{Name: "artifact_revoke", Description: "With owner Face ID, revoke one private artifact publication by operation_id; no new publication.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &yes, OpenWorldHint: &closed}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in ownerPublicationRevokeInput) (*mcp.CallToolResult, artifacts.OwnerDeliveryResult, error) {
			owner, e := a.owner(ctx)
			if e != nil {
				return nil, artifacts.OwnerDeliveryResult{}, failure.BeforeDispatch(e)
			}
			if e = adminops.RequireActive(ctx, in.Session); e != nil {
				return nil, artifacts.OwnerDeliveryResult{}, failure.BeforeDispatch(e)
			}
			if e = a.store.Revoke(owner, in.OperationID); e != nil {
				return nil, artifacts.OwnerDeliveryResult{}, e
			}
			out, e := a.delivery.Status(ctx, owner, in.OperationID, "", false)
			return nil, out, e
		}))
}
