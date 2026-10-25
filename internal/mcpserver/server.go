package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/approval"
	"mcpshka/internal/artifacts"
	"mcpshka/internal/audit"
	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/controlplane"
	"mcpshka/internal/filesystem"
	"mcpshka/internal/gitops"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/laneprovider"
	"mcpshka/internal/mission"
	"mcpshka/internal/networkops"
	"mcpshka/internal/policy"
	"mcpshka/internal/project"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/projectprofile"
	"mcpshka/internal/selfheal"
	"mcpshka/internal/systemdsvc"
	"mcpshka/internal/verify"
	"mcpshka/internal/workbenchruntime"
)

const Version = "0.1.196"

func makeNetworkStageStatus(control controlplane.Snapshot, lane laneprovider.Status, laneErr error, network networkops.StateDigest, networkErr error) NetworkStageStatusResult {
	out := NetworkStageStatusResult{Control: control, LANEState: "unknown", NetworkState: "unknown"}
	if laneErr == nil {
		out.LANE = &lane
		out.LANEState = "observed"
	} else {
		out.Partial = true
		out.Warnings = append(out.Warnings, "LANE status unavailable; network mutation remains gated")
	}
	if networkErr == nil {
		out.Network = &network
		out.NetworkState = "observed"
	} else {
		out.Partial = true
		out.Warnings = append(out.Warnings, "local network snapshot unavailable; no network state inferred")
	}
	return out
}

func leaseRecoveryStatus(status projectlease.Status, activity jobs.ProjectActivity) ProjectLeaseRecoveryStatus {
	out := ProjectLeaseRecoveryStatus{Status: status, Activity: activity, RecoveryBlockers: []string{}}
	out.Reclaimable = false
	out.WriterScopeState = "lease_free"
	out.ParallelWork = "independent_project_or_sibling_worktree"
	out.NextAction = "probe_workflow_claim_and_deploy_then_acquire_this_scope"
	if status.Held {
		out.WriterScopeState = "busy"
		out.NextAction = "use_independent_scope_or_wait_for_holder_release"
		if status.OwnerJobID != "" {
			out.RecoveryBlockers = append(out.RecoveryBlockers, "managed_owner_requires_live_verification")
		} else {
			out.RecoveryBlockers = append(out.RecoveryBlockers, "owner_identity_unverified", "pid_start_time_binding_missing", "deployment_state_unverified")
		}
		if status.ExecutionID == "" {
			out.RecoveryBlockers = append(out.RecoveryBlockers, "legacy_lease_untracked")
		}
	}
	if activity.Count > 0 {
		out.WriterScopeState = "busy"
		out.NextAction = "wait_for_project_jobs_or_use_independent_scope"
		out.RecoveryBlockers = append(out.RecoveryBlockers, "project_jobs_pending")
	}
	return out
}

func New(manager *jobs.Manager, files *filesystem.Service) *mcp.Server {
	return newServer(manager, files, artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive))
}

func newServer(manager *jobs.Manager, files *filesystem.Service, artifactManager *artifacts.Manager) *mcp.Server {
	return newServerWithCoordinator(manager, files, artifactManager, newWorkflowCoordinator(manager))
}

func newServerWithCoordinator(manager *jobs.Manager, files *filesystem.Service, artifactManager *artifacts.Manager, c *workflowCoordinator) *mcp.Server {
	if artifactManager == nil {
		artifactManager = artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "MCPshka", Version: Version}, &mcp.ServerOptions{Instructions: capabilityInstructions})
	git := gitops.New(manager.Policy())
	projects := project.New(manager.Policy())
	profiles := projectprofile.New(manager.Policy())
	deploys := c.deploys
	verifier := verify.New(manager.Policy())
	leases := c.leases
	pipelines := c.pipelines
	guard := c.Guard
	idempotencyStore := idempotency.NewWithDatabase(filepath.Join(filepath.Dir(manager.StateDir()), "idempotency"), manager.Database())
	systemdServices := systemdsvc.NewFromEnvironment()
	dockerService := c.dockerService
	networkService := networkops.New()
	controlService := controlplane.New()
	laneService := laneprovider.New()
	approvalStore := manager.ApprovalStore()
	if approvalStore == nil {
		approvalStore = approval.New(filepath.Join(filepath.Dir(manager.StateDir()), "approvals"))
		manager.SetApprovalStore(approvalStore)
	}
	registry := &toolRegistry{audit: manager.AuditLogger(), server: s, store: idempotencyStore, approvals: approvalStore, leases: leases, readers: map[string]probeHandler{}, tools: map[string]bool{}}
	registry.clients = newClientCatalog(filepath.Join(filepath.Dir(manager.StateDir()), "client-catalog.json"))
	s.AddReceivingMiddleware(registry.clients.middleware)
	registerContractTools(registry)
	registerRootTaskTools(registry, files)
	registerAdminSessionTools(registry, files)
	registerInteractiveFenceRepairTools(registry, manager)
	registerStaleLeaseTools(registry, manager)
	registerStalePermitTools(registry)
	registerPhaseGateTool(registry, manager)
	registerHostTriageTool(registry, dockerService, systemdServices, manager, c.selfHeal)
	registerSelfHealTool(registry, c.selfHeal)
	registerHATools(registry, idempotencyStore)
	registerGuideTool(registry)
	registerProvidersTool(registry)
	registerRoadmapTools(registry, manager)
	registerProjectRepoTools(registry)
	registerReleaseApplyTools(registry)
	registerDiagReleaseTools(registry, manager)
	registerBrowserTools(registry, manager)
	registerClientCatalogTool(registry)
	registerAgentTools(registry)
	registerGitUnlockTool(registry, manager, leases)
	registerRescueTools(registry)
	registerCodexTools(registry, idempotencyStore)
	registerCodexIntentTools(registry, manager.Database())
	registerCodexQueueTools(registry, manager.Database())
	registerCodexAdmissionTools(registry)
	registerCodexRoutePreview(registry)
	registerDockerTerminalTools(registry)
	registerStateTools(registry, manager, idempotencyStore)
	registerPipelineTools(registry, pipelines)
	integrations := c.integrations
	registerIntegrationTools(registry, integrations)
	registerIntegrationAdminTools(registry, integrations)
	registerExecutorFenceTools(registry, manager)
	registerExecutorRuntimeStatus(registry, manager)
	registerIntegrationRecoveryTools(registry, manager)
	registerIntegrationWorkerTools(registry, manager)
	registerIntegrationPublishTool(registry, manager, c.Guard, integrations)
	registerProjectContext(registry, manager)
	registerCloudFanIn(registry)
	registerCloudAgent(registry)
	registerCloudTaskStatus(registry, manager.Database())
	registerCloudDispatch(registry, manager.Database())
	registerCloudCodex(registry)
	registerWorkYield(registry, manager, leases)
	registerRecoveryDiagnosis(registry, manager, leases)
	healthCollector := newHealthCollector(manager, controlService, systemdServices, dockerService, laneService, c.selfHeal)
	missionReader := newMissionReader(manager)
	missionController := mission.NewController(manager.Database(), git, func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
		reader := registry.readers[name]
		if reader == nil {
			return nil, fmt.Errorf("read-only mission dependency unavailable: %s", name)
		}
		out, err := reader(ctx, args)
		if err != nil {
			return nil, err
		}
		return object(out)
	})
	registerMissionTools(registry, missionReader, missionController)
	registerMissionControllerTools(registry, missionController, idempotencyStore)
	registerHealthTools(registry, healthCollector)
	registry.health = healthCollector
	registerKnowledgeDIAG(registry, manager)
	registerStorage(registry, manager)
	registerStorageConnect(registry, manager)
	registerDockerSmoke(registry, manager)
	registerKnowledgeLocal(registry, manager)
	inbox := artifactInbox(manager)
	registerArtifactUploads(registry, manager, inbox)
	registerReleases(registry, manager, idempotencyStore)
	registerForgeCI(registry, manager, idempotencyStore)
	deps := &serverDeps{manager: manager, files: files, artifactManager: artifactManager, git: git, projects: projects,
		profiles: profiles, deploys: deploys, verifier: verifier, leases: leases, pipelines: pipelines, guard: guard,
		idempotencyStore: idempotencyStore, systemdServices: systemdServices, dockerService: dockerService,
		networkService: networkService, controlService: controlService, laneService: laneService,
		approvalStore: approvalStore, healthCollector: healthCollector, inbox: inbox, integrations: integrations, c: c, s: s}
	registerSystemTools(registry, deps)
	registerNetworkTools(registry, deps)
	registerApprovalTools(registry, deps)
	registerServiceTools(registry, deps)
	registerDockerTools(registry, deps)
	registerJobTools(registry, deps)
	registerFilesystemTools(registry, deps)
	registerHostTools(registry, deps)
	registerProjectTools(registry, deps)
	registerLeaseTools(registry, deps)
	registerDeployTools(registry, deps)
	registerCapabilityTools(registry, manager.Policy())
	registry.validate()
	return s
}

type trafficRouteCompatPlan struct {
	Operation      string
	BrokerArgs     []string
	IdempotencyKey string
}

func parseTrafficRouteCompat(command string, args []string) (trafficRouteCompatPlan, bool, error) {
	command = strings.TrimSpace(command)
	if (command != "mcpshka" && command != "/usr/local/bin/mcpshka") || len(args) == 0 || args[0] != "traffic-route" {
		return trafficRouteCompatPlan{}, false, nil
	}
	tail := args[1:]
	if len(tail) == 0 {
		return trafficRouteCompatPlan{}, true, errors.New("usage: mcpshka traffic-route [start|status|report] ...")
	}
	switch tail[0] {
	case "start":
		if len(tail) != 9 || tail[1] != "--client" || tail[3] != "--mac" || tail[5] != "--duration" || tail[7] != "--request-id" {
			return trafficRouteCompatPlan{}, true, errors.New("usage: mcpshka traffic-route start --client <ipv4> --mac <mac> --duration <10..900> --request-id <id>")
		}
		requestID := strings.TrimSpace(tail[8])
		if requestID == "" || len(requestID) > 128 || strings.ContainsAny(requestID, "\x00\r\n\t") {
			return trafficRouteCompatPlan{}, true, errors.New("invalid traffic-route request id")
		}
		return trafficRouteCompatPlan{
			Operation: "start",
			BrokerArgs: []string{
				"start", "--client", tail[2], "--mac", tail[4], "--duration", tail[6],
				"--root", "/var/lib/diag/traffic-runs",
			},
			IdempotencyKey: "compat-traffic-route:" + requestID,
		}, true, nil
	case "status", "report":
		if len(tail) != 3 || tail[1] != "--run" {
			return trafficRouteCompatPlan{}, true, fmt.Errorf("usage: mcpshka traffic-route %s --run <run_id>", tail[0])
		}
		return trafficRouteCompatPlan{
			Operation:  tail[0],
			BrokerArgs: []string{tail[0], "--run", tail[2], "--root", "/var/lib/diag/traffic-runs", "--json"},
		}, true, nil
	default:
		return trafficRouteCompatPlan{}, true, fmt.Errorf("unsupported traffic-route operation %q", tail[0])
	}
}

func runTrafficRouteCompat(
	ctx context.Context,
	manager *jobs.Manager,
	store *idempotency.Store,
	in ExecStartInput,
	plan trafficRouteCompatPlan,
) (jobs.Snapshot, error) {
	if len(in.Env) != 0 || strings.TrimSpace(in.ApprovalToken) != "" {
		return jobs.Snapshot{}, errors.New("traffic-route compatibility shim does not accept env or approval_token")
	}
	cwd, err := manager.Policy().CheckWorkdir(in.Workdir)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	if _, err := manager.Policy().DecideCommandForWorkdir(in.Command, in.Args, cwd); err != nil {
		return jobs.Snapshot{}, err
	}

	runBroker := func() (string, error) {
		raw, err := brokerclient.Run(ctx, "diag-traffic", plan.BrokerArgs...)
		return string(raw), err
	}
	var output string
	if plan.Operation == "start" {
		payload := struct {
			BrokerArgs []string
		}{BrokerArgs: plan.BrokerArgs}
		output, err = runIdempotent(store, plan.IdempotencyKey, "compat_traffic_route_start", payload, runBroker)
	} else {
		output, err = runBroker()
	}
	if err != nil {
		return jobs.Snapshot{}, err
	}
	if logger := manager.AuditLogger(); logger != nil {
		_ = logger.Log(audit.Event{
			Type: "compat_traffic_route", Command: in.Command, Args: in.Args, Workdir: cwd, Result: "ok",
			Details: map[string]any{"operation": plan.Operation},
		})
	}
	return manager.StartWithOptions(
		"/usr/bin/printf",
		[]string{"%s", output},
		cwd,
		jobs.StartOptions{
			OutputLimitBytes: 128 * 1024,
			Timeout:          10 * time.Second,
			MemoryLimitBytes: 64 * 1024 * 1024,
			CPUTimeLimit:     5 * time.Second,
			ProcessLimit:     4,
			CPUQuotaPercent:  100,
		},
	)
}

func runIdempotent[T any](store *idempotency.Store, key, operation string, payload any, fn func() (T, error)) (T, error) {
	var zero T
	if strings.TrimSpace(key) == "" {
		return fn()
	}
	fingerprint, err := idempotency.Fingerprint(operation, payload)
	if err != nil {
		return zero, err
	}
	begin, err := store.Begin(key, operation, fingerprint)
	if err != nil {
		return zero, err
	}
	if !begin.Fresh {
		var replay T
		state, readErr := store.ReadResult(key, operation, fingerprint, &replay)
		if readErr != nil {
			return zero, readErr
		}
		switch state {
		case idempotency.Completed:
			return replay, nil
		case idempotency.Failed:
			if begin.Entry.Error == "" {
				return zero, errors.New("previous idempotent attempt failed")
			}
			return zero, errors.New("previous idempotent attempt failed: " + begin.Entry.Error)
		case idempotency.Pending:
			return zero, errors.New("idempotent operation is PENDING; previous outcome is unknown, reconcile state before retrying with a new key")
		default:
			return zero, fmt.Errorf("invalid idempotency state %q", state)
		}
	}

	out, err := fn()
	if err != nil {
		var unknown interface{ UnknownOutcome() bool }
		if errors.As(err, &unknown) && unknown.UnknownOutcome() {
			return zero, err
		}
		if persistErr := store.Fail(key, operation, fingerprint, err); persistErr != nil {
			return zero, fmt.Errorf("%w; additionally failed to persist idempotency failure: %v", err, persistErr)
		}
		return zero, err
	}
	if err := store.Complete(key, operation, fingerprint, out); err != nil {
		return zero, fmt.Errorf("operation completed but idempotency completion could not be persisted; outcome is unknown: %w", err)
	}
	return out, nil
}

const (
	goTestMemoryLimit  = int64(1536 * 1024 * 1024)
	goTestCPUTimeLimit = time.Hour
)

func projectJobOptions(timeoutSeconds, outputLimitBytes int64) jobs.StartOptions {
	opts := jobs.StartOptions{OutputLimitBytes: outputLimitBytes}
	if timeoutSeconds <= 0 {
		return opts
	}
	maxSeconds := int64(jobs.MaxJobTimeout / time.Second)
	if timeoutSeconds > maxSeconds {
		opts.Timeout = jobs.MaxJobTimeout
	} else {
		opts.Timeout = time.Duration(timeoutSeconds) * time.Second
	}
	return opts
}

func profileJobOptions(plan projectprofile.Plan, requestedTimeout, requestedOutput int64) jobs.StartOptions {
	timeout := plan.TimeoutSeconds
	if requestedTimeout > 0 && requestedTimeout < timeout {
		timeout = requestedTimeout
	}
	output := plan.OutputLimitBytes
	if requestedOutput > 0 && requestedOutput < output {
		output = requestedOutput
	}
	opts := projectJobOptions(timeout, output)
	if plan.Profile == "mcpshka" {
		opts.PrivateTemp = true
		opts.Env = map[string]string{"GOMAXPROCS": "2"}
	}
	return opts
}

func RunStdio(ctx context.Context) error {
	manager, files, coordinator, stop, err := newServicesFromEnv()
	if err != nil {
		return err
	}
	defer stop()
	return newServerWithCoordinator(manager, files, nil, coordinator).Run(ctx, &mcp.StdioTransport{})
}

func RunHTTP(ctx context.Context, addr, token string) error {
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	if err := requireLoopbackAddr(addr); err != nil {
		return err
	}
	authFile := strings.TrimSpace(os.Getenv("MCPSHKA_AUTH_FILE"))
	if authFile == "" && strings.TrimSpace(token) == "" {
		return errors.New("MCPSHKA_TOKEN or MCPSHKA_AUTH_FILE is required for mcp-http")
	}
	authenticator, err := authn.New(authFile, token)
	if err != nil {
		return fmt.Errorf("configure MCP HTTP authentication: %w", err)
	}

	manager, files, coordinator, stop, err := newServicesFromEnv()
	if err != nil {
		return err
	}
	defer stop()

	mainHandler, mcpHandler := httpHandlers(manager, files, authenticator, artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive), coordinator)
	// Optional Face ID portal has a separate socket. MCP is reachable there
	// only through the OAuth connector (MCPSHKA_OAUTH_ISSUER), never with the
	// static bearer tokens. A missing origin disables the listener entirely.
	connector, err := newOAuthServer(manager.Database(), authenticator, mcpHandler)
	if err != nil {
		return fmt.Errorf("OAuth connector setup: %w", err)
	}
	portalListener, err := openPasskeyListener()
	if err != nil {
		return fmt.Errorf("passkey listener setup: %w", err)
	}
	var portalServer *http.Server
	var portalErrors chan error
	if portalListener != nil {
		portalServer = &http.Server{Handler: passkeyOnlyHandler(connector), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
		portalErrors = make(chan error, 1)
		go func() { portalErrors <- portalServer.Serve(portalListener) }()
		defer portalServer.Close()
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           mainHandler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       90 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	select {
	case err := <-portalErrors:
		_ = srv.Close()
		if errors.Is(err, http.ErrServerClosed) {
			return errors.New("passkey portal stopped unexpectedly")
		}
		return fmt.Errorf("passkey portal: %w", err)
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if portalServer != nil {
			if err := portalServer.Shutdown(shutdownCtx); err != nil {
				return err
			}
		}
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return err
		}
		err := <-errCh
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

func HTTPHandler(manager *jobs.Manager, args ...any) http.Handler {
	files := filesystem.NewWithAudit(manager.Policy(), manager.AuditLogger())
	token := ""
	switch len(args) {
	case 1:
		token, _ = args[0].(string)
	case 2:
		if supplied, ok := args[0].(*filesystem.Service); ok && supplied != nil {
			files = supplied
		}
		token, _ = args[1].(string)
	}
	artifactManager := artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive)
	return httpHandlerWithArtifacts(manager, files, token, artifactManager)
}

func httpHandlerWithArtifacts(manager *jobs.Manager, files *filesystem.Service, token string, artifactManager *artifacts.Manager) http.Handler {
	authenticator, err := authn.New("", token)
	if err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
		})
	}
	return httpHandlerWithAuthenticator(manager, files, authenticator, artifactManager)
}

func httpHandlerWithAuthenticator(manager *jobs.Manager, files *filesystem.Service, authenticator *authn.Authenticator, artifactManager *artifacts.Manager) http.Handler {
	return httpHandlerWithCoordinator(manager, files, authenticator, artifactManager, newWorkflowCoordinator(manager))
}

func httpHandlerWithCoordinator(manager *jobs.Manager, files *filesystem.Service, authenticator *authn.Authenticator, artifactManager *artifacts.Manager, c *workflowCoordinator) http.Handler {
	mux, _ := httpHandlers(manager, files, authenticator, artifactManager, c)
	return mux
}

// httpHandlers returns the loopback API and the bare MCP handler the OAuth
// connector mounts behind its own token check on the public portal.
func httpHandlers(manager *jobs.Manager, files *filesystem.Service, authenticator *authn.Authenticator, artifactManager *artifacts.Manager, c *workflowCoordinator) (*http.ServeMux, http.Handler) {
	server := newServerWithCoordinator(manager, files, artifactManager, c)
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(r *http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status":  "ok",
			"name":    "MCPshka",
			"version": Version,
		})
	})
	mux.Handle("/mcp", bearerAuth(authenticator, mcpHandler))
	mux.Handle("/artifacts/", bearerAuth(authenticator, artifactDownloadHandler(artifactManager)))
	return mux, mcpHandler
}

func artifactDownloadHandler(manager *artifacts.Manager) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/artifacts/")
		if id == "" || strings.Contains(id, "/") {
			http.NotFound(w, r)
			return
		}
		ticket, file, err := manager.Open(id)
		if err != nil {
			switch {
			case errors.Is(err, artifacts.ErrExpired):
				http.Error(w, "artifact ticket expired", http.StatusGone)
			case errors.Is(err, artifacts.ErrChanged):
				http.Error(w, "artifact changed since ticket creation", http.StatusConflict)
			default:
				http.NotFound(w, r)
			}
			return
		}
		defer file.Close()

		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", ticket.ContentType)
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": ticket.Name}))
		http.ServeContent(w, r, ticket.Name, ticket.ModTime, file)
	})
}

func bearerAuth(authenticator *authn.Authenticator, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Get("Authorization")
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || authenticator == nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		identity, err := authenticator.Authenticate(token)
		if err != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r.WithContext(authn.WithIdentity(r.Context(), identity)))
	})
}

func newServicesFromEnv() (*jobs.Manager, *filesystem.Service, *workflowCoordinator, func(), error) {
	if _, err := selfheal.FromEnvironment(); err != nil {
		return nil, nil, nil, nil, err
	}
	stateDir := os.Getenv("MCPSHKA_STATE_DIR")
	if stateDir == "" {
		stateDir = "/var/lib/mcpshka/jobs"
	}
	auditPath := os.Getenv("MCPSHKA_AUDIT_PATH")
	if auditPath == "" {
		auditPath = filepath.Join(filepath.Dir(stateDir), "audit.jsonl")
	}
	logger, err := audit.New(auditPath, 2*1024*1024)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	p := policy.Default()
	if profile := strings.TrimSpace(os.Getenv("MCPSHKA_DEFAULT_ROLE_PROFILE")); profile != "" {
		if err := p.SetDefaultProfile(profile); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("MCPSHKA_DEFAULT_ROLE_PROFILE: %w", err)
		}
	}
	if raw := strings.TrimSpace(os.Getenv("MCPSHKA_PROJECT_PROFILES")); raw != "" {
		var overrides map[string]string
		if err := json.Unmarshal([]byte(raw), &overrides); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("MCPSHKA_PROJECT_PROFILES: %w", err)
		}
		for root, profile := range overrides {
			if err := p.SetProjectProfile(root, profile); err != nil {
				return nil, nil, nil, nil, fmt.Errorf("MCPSHKA_PROJECT_PROFILES %q: %w", root, err)
			}
		}
	}
	manager, err := jobs.NewWithAudit(stateDir, p, logger)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	manager.UseHostHeavyQueue()
	// Project tests run only through the sealed root Workbench recipe.
	// Registered profiles let any onboarded repository run its sealed test.
	projectprofile.SetRegistry(manager.Database())
	manager.SetExternalRuntime(workbenchruntime.New(p))
	scopeMode := strings.ToLower(strings.TrimSpace(os.Getenv("MCPSHKA_JOB_SCOPES")))
	if scopeMode != "0" && scopeMode != "false" && scopeMode != "off" {
		if err := manager.EnableSystemdScopes(); err != nil {
			return nil, nil, nil, nil, fmt.Errorf("enable per-job systemd scopes: %w", err)
		}
	}
	files := filesystem.NewWithAudit(p, logger)
	stopReaper := manager.StartReaper(10*time.Minute, 24*time.Hour)
	stopPruner := func() {}
	if db := manager.Database(); db != nil {
		stopPruner = idempotency.StartPruner(db, 10*time.Minute, func(n int, err error) {
			result := fmt.Sprintf("%d expired receipts removed", n)
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{Type: "idempotency_pruned", Result: result})
		})
	}
	coordinator := newWorkflowCoordinator(manager)
	coordinator.leases.MaintainManaged(manager, coordinator.deploys)
	stopMaintenance := startWorkflowMaintenance(10*time.Second, coordinator.Maintain, func(err error) {
		_ = logger.Log(audit.Event{Type: "workflow_maintenance", Result: err.Error()})
	})
	stopSelfHeal := coordinator.selfHeal.Start(func(err error) {
		_ = logger.Log(audit.Event{Type: "self_heal_pass", Result: err.Error()})
	})
	stop := func() {
		stopSelfHeal()
		if err := stopMaintenance(5 * time.Second); err != nil {
			_ = logger.Log(audit.Event{Type: "workflow_maintenance_shutdown", Result: err.Error()})
		}
		stopReaper()
		stopPruner()
		if err := manager.Close(5 * time.Second); err != nil {
			_ = logger.Log(audit.Event{Type: "manager_shutdown_error", Result: err.Error()})
		}
	}
	return manager, files, coordinator, stop, nil
}

func requireLoopbackAddr(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("invalid MCPSHKA_HTTP_ADDR: %w", err)
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return fmt.Errorf("mcp-http currently requires a loopback bind address, got %q", addr)
	}
	return nil
}

// rawJSONSchemas describes embedded raw JSON as any JSON value.
var rawJSONSchemas = map[reflect.Type]*jsonschema.Schema{reflect.TypeFor[json.RawMessage](): {}}
