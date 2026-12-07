package releasetools

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/authn"
	"mcpshka/internal/gitprovider"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/releaseapplystatus"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/statestore"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/adminops"
	"mcpshka/internal/tools/workyield"
)

var releaseApplyVersion = regexp.MustCompile(`^0\.[0-9]{1,4}\.[0-9]{1,6}$`)

type ReleaseApplyInput struct {
	SessionID      string `json:"admin_session_id" jsonschema:"Active Face ID window."`
	Version        string `json:"version" jsonschema:"Release version, for example 0.1.173; the commit's server.go must declare it."`
	StoreID        string `json:"store_id,omitempty" jsonschema:"Protected repository store ID (32 hex); its main must be the built commit."`
	BuildPermit    string `json:"build_permit,omitempty" jsonschema:"Install now: permit_id from release_build_prepare (sealed, successful). Not used by queue/cancel."`
	TestPermit     string `json:"test_permit,omitempty" jsonschema:"Install now: fenced successful module or GitVerse test permit of the same commit. Not used by queue/cancel."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
	Action         string `json:"action,omitempty" jsonschema:"Empty: install now. queue: autorelease branch+commit (the server drives CI, ship, build, install, verify itself in your Face ID window). cancel: stop a queued autorelease before integration starts. rollback: restore the previous card version or base train from the running version."`
	Branch         string `json:"branch,omitempty" jsonschema:"With action=queue: branch holding the commit."`
	Commit         string `json:"commit,omitempty" jsonschema:"With action=queue: full 40-hex commit."`
	ShipItem       string `json:"ship_item,omitempty" jsonschema:"With action=queue: integration_ship id that already shipped this commit by hand, with its original branch and evidence; the queue continues it."`
	Evidence       string `json:"evidence,omitempty" jsonschema:"With action=queue: integration_ship evidence, auto (default), ci, gitverse, distributed or module."`
}

type ReleaseApplyOutput struct {
	Queue       *releasequeue.View `json:"queue,omitempty"`
	Version     string             `json:"version"`
	Commit      string             `json:"commit"`
	Controller  string             `json:"controller_sha256"`
	Broker      string             `json:"broker_sha256"`
	TestKind    string             `json:"test_evidence"`
	OperationID string             `json:"operation_id"`
	Unit        string             `json:"unit"`
	State       string             `json:"state"`
	Reason      string             `json:"reason,omitempty"`
}

type ReleaseApplyStatusInput struct {
	Version string `json:"version" jsonschema:"Version passed to release_apply."`
}

type ReleaseApplyStatusOutput = releaseapplystatus.Output

func releaseApplyUnitName(version string) string {
	return "mcpshka-release-apply-" + strings.ReplaceAll(version, ".", "")
}

type ApplyStatus struct {
	Installed  func(context.Context) string
	UnitOutput func(context.Context, ...string) ([]byte, error)
	Root       func(context.Context, string) ([]byte, error)
}

func RegisterApply(add func(tooldef.Def), db *statestore.DB, store *idempotency.Store, status ApplyStatus) {
	closed, destructive := false, false
	add(tooldef.New(&mcp.Tool{
		Name:        "release_apply",
		Description: "Install a release under the Face ID window without the owner's SSH apply: root checks the sealed local release receipt (build + fenced test of one commit), that the commit is the protected store's main and declares version, re-hashes the root-owned images, stages candidates, helper and plan from that commit, runs coordinated-upgrade --check and starts --apply in its own unit (it restarts MCPshka and rolls both binaries back if health fails). Returns APPLYING; follow with release_apply_status after the restart. action=queue «выпусти сам» (version, branch, commit, store_id): a watcher in the server then drives integration_ship, release_build_prepare, release_local, this install and project_verify itself, as you and only in your live Face ID window (it waits with a reminder otherwise); action=cancel stops it before integration starts; progress is release_apply_status.queue. action=rollback restores the verified previous 0.X.(Y-1) pair of the running card version under Face ID.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ReleaseApplyInput) (*mcp.CallToolResult, ReleaseApplyOutput, error) {
		owner, err := adminops.Owner(ctx)
		if err != nil {
			return nil, ReleaseApplyOutput{}, err
		}
		if !releaseApplyVersion.MatchString(in.Version) {
			return nil, ReleaseApplyOutput{}, errors.New("version must look like 0.1.173")
		}
		if in.Action == "rollback" {
			key := workyield.Hash(owner + "\x00release-card-rollback\x00" + in.IdempotencyKey)
			out, err := idempotency.Run(store, key, "release-card-rollback", in, func() (ReleaseApplyOutput, error) {
				return adminops.Run[ReleaseApplyOutput](ctx, "release-card-rollback", in.SessionID, owner, in.Version)
			})
			return nil, out, err
		}
		if in.Action != "" {
			identity, _ := authn.IdentityFromContext(ctx)
			q, err := idempotency.Run(store, in.IdempotencyKey, "release_queue", in, func() (releasequeue.View, error) {
				return releasequeue.Mutate(db, identity, releasequeue.Input{Action: in.Action, Version: in.Version, Branch: in.Branch, Commit: in.Commit, StoreID: in.StoreID, ShipItem: in.ShipItem, Evidence: in.Evidence, IdempotencyKey: in.IdempotencyKey}, time.Now().UTC())
			})
			if in.Action == "cancel" && err == nil && q.Stage == "CANCELLED" { // 30.11: its sealed test must not keep the H96 queue
				_, _ = adminops.Run[map[string]any](ctx, "abort-tests", in.SessionID, owner, q.Commit)
				sweep, stop := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
				go func() { defer stop(); _, _ = gitprovider.CancelCommit(sweep, "/root/repos/mcpshka", q.Commit) }()
			}
			return nil, ReleaseApplyOutput{Version: in.Version, Commit: q.Commit, State: q.Stage, Queue: &q}, err
		}
		out, err := idempotency.Run(store, in.IdempotencyKey, "release_apply", in, func() (ReleaseApplyOutput, error) {
			return adminops.Run[ReleaseApplyOutput](ctx, "release-apply", in.SessionID, owner, in.Version, in.StoreID, in.BuildPermit, in.TestPermit)
		})
		return nil, out, err
	}))
	add(tooldef.New(&mcp.Tool{
		Name:        "release_apply_status",
		Description: "State of a release_apply: installed version from /healthz and the apply unit's systemd state. INSTALLED only with successful root audit and matching running version; HOLD includes the root failure and traceback; queue is the autorelease of this version (stage, detail, history, chain commit → CI permit → candidate → installed → rollback); stages keeps implementation_complete, integrated, production_verified and accepted apart. Read-only.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ReleaseApplyStatusInput) (*mcp.CallToolResult, ReleaseApplyStatusOutput, error) {
		if !releaseApplyVersion.MatchString(in.Version) {
			return nil, ReleaseApplyStatusOutput{}, errors.New("version must look like 0.1.173")
		}
		return nil, releaseapplystatus.Read(ctx, db, in.Version, releaseApplyUnitName(in.Version), status.Installed, status.UnitOutput, status.Root), nil
	}))
}
