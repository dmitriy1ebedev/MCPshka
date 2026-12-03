package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"mcpshka/internal/calllog"
	"mcpshka/internal/ownerweb"
	"mcpshka/internal/tools/approvedtask"
	"mcpshka/internal/tools/gitunlock"
	"mcpshka/internal/webpush"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/approval"
	"mcpshka/internal/artifacts"
	"mcpshka/internal/audit"
	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/cardlane"
	"mcpshka/internal/cardlane/train"
	"mcpshka/internal/controlplane"
	"mcpshka/internal/effectreconcile"
	"mcpshka/internal/filesystem"
	"mcpshka/internal/gitops"
	"mcpshka/internal/haprovider"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/issues"
	"mcpshka/internal/jobs"
	"mcpshka/internal/laneprovider"
	"mcpshka/internal/mcptransport"
	"mcpshka/internal/mission"
	"mcpshka/internal/networkops"
	"mcpshka/internal/project"
	"mcpshka/internal/projectjobs"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/projectprofile"
	"mcpshka/internal/runnerhub"
	"mcpshka/internal/serverruntime"
	"mcpshka/internal/systemdsvc"
	"mcpshka/internal/toolcontract"
	"mcpshka/internal/tooldef"
	"mcpshka/internal/tools/autonomy"
	"mcpshka/internal/tools/execroute"
	"mcpshka/internal/tools/jobgc"
	"mcpshka/internal/tools/jobtools"
	"mcpshka/internal/tools/processtools"
	"mcpshka/internal/toolstats"
	"mcpshka/internal/verify"
)

const Version = "0.23.6"

func makeNetworkStageStatus(control controlplane.Snapshot, lane laneprovider.Status, laneErr error, network networkops.StateDigest, networkErr error) NetworkStageStatusResult {
	return toolcontract.MakeNetworkStageStatus(control, lane, laneErr, network, networkErr)
}
func leaseRecoveryStatus(status projectlease.Status, activity jobs.ProjectActivity) ProjectLeaseRecoveryStatus {
	return toolcontract.LeaseRecoveryStatus(status, activity)
}

// toolSchemaCache shares inferred and resolved tool schemas between server
// builds: inferring and resolving ~330 schemas took most of each New() (2-3 s
// on H96), which made internal/mcpserver hit the 10 min test limit.
var toolSchemaCache = mcp.NewSchemaCache()

func New(manager *jobs.Manager, files *filesystem.Service) *mcp.Server {
	return newServer(manager, files, artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive))
}

func newServer(manager *jobs.Manager, files *filesystem.Service, artifactManager *artifacts.Manager) *mcp.Server {
	return newServerWithCoordinator(manager, files, artifactManager, newWorkflowCoordinator(manager))
}

func newServerWithCoordinator(manager *jobs.Manager, files *filesystem.Service, artifactManager *artifacts.Manager, c *workflowCoordinator) *mcp.Server {
	full, _ := newServers(manager, files, artifactManager, c)
	return full
}

// newServers builds the full server and the compact chat surface over one
// registry, so both share handlers, stores and gates.
func newServers(manager *jobs.Manager, files *filesystem.Service, artifactManager *artifacts.Manager, c *workflowCoordinator) (*mcp.Server, *mcp.Server) {
	if artifactManager == nil {
		artifactManager = artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive)
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "MCPshka", Version: Version}, &mcp.ServerOptions{Instructions: capabilityInstructions, HasTools: true, SchemaCache: toolSchemaCache})
	git := gitops.New(manager.Policy())
	projects := project.New(manager.Policy())
	profiles := projectprofile.New(manager.Policy())
	deploys := c.deploys
	verifier := verify.New(manager.Policy())
	leases := c.leases
	pipelines := c.pipelines
	pluginHub.Dir = filepath.Join(filepath.Dir(manager.StateDir()), "mcphub")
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
	registry := &toolRegistry{audit: manager.AuditLogger(), server: s, store: idempotencyStore, approvals: approvalStore, leases: leases, git: git, readers: map[string]probeHandler{}, tools: map[string]bool{}}
	registry.clients = newClientCatalog(filepath.Join(filepath.Dir(manager.StateDir()), "client-catalog.json"))
	s.AddReceivingMiddleware(registry.clients.Middleware)
	s.AddReceivingMiddleware(failureMetadata)
	s.AddReceivingMiddleware(schemaHints(registry))
	s.AddReceivingMiddleware(refuseRetiredTools)
	s.AddReceivingMiddleware(calllog.For(filepath.Dir(manager.StateDir())).Middleware) // P0-5
	registerContractTools(registry)
	registerRootTaskTools(registry, files)
	registerAdminSessionTools(registry, files, manager.Database())
	registerInteractiveFenceRepairTools(registry, manager)
	registerStaleLeaseTools(registry, manager)
	registerStalePermitTools(registry)
	registerPhaseGateTool(registry, manager)
	registerIssueTools(registry, manager)
	registerHostTriageTool(registry, dockerService, systemdServices, manager, c.selfHeal)
	registerSelfHealTool(registry, c.selfHeal)
	registerHATools(registry, idempotencyStore)
	registerGuideTool(registry)
	registerProvidersTool(registry)
	registerGitProviderTools(registry)
	registerGitProviderPush(registry, manager)
	registerToolUsage(registry, manager.Database())
	autonomy.Register(registry.install, manager)
	registerSalvageTool(registry, git)
	registerHostRebootPlan(registry, manager)
	registerRoadmapTools(registry, manager)
	registerProjectRepoTools(registry)
	registerReleaseApplyTools(registry, manager.Database())
	registerReleaseQueue(registry, manager, git)
	registerDiagReleaseTools(registry, manager)
	registerProjectRelease(registry)
	registerBrowserTools(registry, manager)
	registerDocTools(registry, manager)
	registerClientCatalogTool(registry)
	registerAgentTools(registry, manager)
	gitunlock.Register(registry.install, registry.store, manager, leases)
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
	ownerweb.ToolCall = ownerWebToolCall(registry)
	registerRunnerTools(registry, runnerhub.Default)
	if os.Getenv("MCPSHKA_DISABLE_OPTIONAL_SERVICES") == "" {
		missionReader := newMissionReader(manager)
		missionController := mission.NewController(manager.Database(), git, func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
			reader := registry.lookupTool(name).reader
			if reader == nil {
				return nil, fmt.Errorf("read-only mission dependency unavailable: %s", name)
			}
			out, err := reader(ctx, args)
			if err != nil {
				return nil, err
			}
			return object(out)
		})
		missionController.WorkflowControl = func(id, task, mode string, deadline *time.Time) error {
			if err := pipelines.BindMission(id, task, deadline); err != nil {
				return err
			}
			if mode == "bind" {
				return nil
			}
			return pipelines.ControlMission(id, task, mode)
		}
		missionController.WorkflowDispatch = func(plan projectprofile.PipelinePin, task string, deadline *time.Time, snapshot []byte) error {
			_, err := pipelines.StartMission(plan, task, deadline, snapshot)
			return err
		}
		pipelines.OnTerminal = missionController.WorkflowCompleted
		c.missions = missionController
		wireOffbox(manager)
		registerMissionTools(registry, missionReader, missionController)
		registerMissionControllerTools(registry, missionController, idempotencyStore)
		registerMemory(registry, manager)
		registerForgeCI(registry, manager, idempotencyStore)
	}
	healthCollector := newHealthCollector(manager, controlService, systemdServices, dockerService, laneService, registry, c.selfHeal)
	registerHealthTools(registry, healthCollector)
	registerOwnerPortal(registry, healthCollector, manager.Database())
	registerTaskPlan(registry)
	registry.health = healthCollector
	registerKnowledgeDIAG(registry, manager)
	registerDIAGObserver(registry)
	registerStorage(registry, manager)
	registerStorageConnect(registry, manager)
	registerDockerSmoke(registry, manager)
	registerKnowledgeLocal(registry, manager)
	registerBrain(registry, manager.StateDir())
	inbox := artifactInbox(manager)
	registerArtifactUploads(registry, manager, inbox)
	registerReleases(registry, manager, idempotencyStore)
	deps := &serverDeps{manager: manager, files: files, artifactManager: artifactManager, git: git, projects: projects,
		profiles: profiles, deploys: deploys, verifier: verifier, leases: leases, pipelines: pipelines,
		idempotencyStore: idempotencyStore, systemdServices: systemdServices, dockerService: dockerService,
		networkService: networkService, controlService: controlService, laneService: laneService,
		approvalStore: approvalStore, healthCollector: healthCollector, inbox: inbox, integrations: integrations, c: c, s: s}
	registerSystemTools(registry, deps)
	registerNetworkTools(registry, deps)
	registerApprovalTools(registry, deps)
	registerServiceTools(registry, deps)
	registerDockerTools(registry, deps)
	registry.receipts = manager
	jobtools.Service{
		Manager: manager, Store: idempotencyStore, RunExecCompat: deps.runExecCompat, NoteExec: issues.NoteExec,
		AuthorizeScopedReceipt: authorizeScopedWorkReceipt, AuthorizeUploadReceipt: authorizeUploadReceipt,
	}.Register(registry.install)
	jobgc.Register(registry.install, manager, registry.store, requireActiveAdmin)
	processtools.Register(registry.install, manager, uploadOwner, execroute.TestRunnerRoute)
	registerFilesystemTools(registry, deps)
	registerHostTools(registry, deps)
	registerProjectTools(registry, deps)
	registerLeaseTools(registry, deps)
	registerDeployTools(registry, deps)
	registerCapabilityTools(registry, manager.Policy())
	registerIntegrationShip(registry, integrations)
	registry.validate()
	return s, newCoreServer(registry)
}

func runIdempotent[T any](store *idempotency.Store, key, operation string, payload any, fn func() (T, error)) (T, error) {
	return idempotency.Run(store, key, operation, payload, fn)
}

const (
	goTestMemoryLimit  = projectjobs.TestMemoryLimit
	goTestCPUTimeLimit = projectjobs.TestCPUTimeLimit
)

var projectJobOptions = projectjobs.Options
var profileJobOptions = projectjobs.ProfileOptions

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
	// Lifetime tool usage (MCP-151): only the long-lived HTTP server owns the ledger.
	defer toolstats.Default.Persist(filepath.Join(filepath.Dir(manager.StateDir()), "tool-usage.json"), time.Minute)()

	mainHandler, mcpHandler := httpHandlers(manager, files, authenticator, artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive), coordinator)
	// Optional Face ID portal has a separate socket. MCP is reachable there
	// only through the OAuth connector (MCPSHKA_OAUTH_ISSUER), never with the
	// static bearer tokens. A missing origin disables the listener entirely.
	ownerweb.ContinueApproval, ownerweb.IssuesAPI, ownerweb.IssuesPage = approvedtask.ContinuePortal, issuesAPI, issuesPage
	ownerweb.MemoryDir, ownerweb.Plugins = manager.StateDir(), pluginHub
	ownerweb.ReleaseVersion, ownerweb.TrainSummary = cardlane.Describe(manager.Database(), Version), train.Describe(manager.Database(), Version)
	ownerweb.PushStore = webpush.Shared(webpush.Dir(manager.StateDir()))
	connector, err := ownerweb.NewOAuthServer(manager.Database(), authenticator, mcpHandler)
	if err != nil {
		return fmt.Errorf("OAuth connector setup: %w", err)
	}
	portalListener, err := ownerweb.OpenPasskeyListener()
	if err != nil {
		return fmt.Errorf("passkey listener setup: %w", err)
	}
	var portalHandler http.Handler
	if portalListener != nil {
		portalHandler = ownerweb.PasskeyOnlyHandler(connector)
	}
	return mcptransport.Serve(ctx, addr, mainHandler, portalListener, portalHandler)
}

func HTTPHandler(manager *jobs.Manager, args ...any) http.Handler {
	files := filesystem.NewWithAudit(manager.Policy(), manager.AuditLogger())
	artifactManager := artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive)
	token := ""
	switch len(args) {
	case 1:
		if a, ok := args[0].(*authn.Authenticator); ok && a != nil {
			return httpHandlerWithAuthenticator(manager, files, a, artifactManager)
		}
		token, _ = args[0].(string)
	case 2:
		if supplied, ok := args[0].(*filesystem.Service); ok && supplied != nil {
			files = supplied
		}
		token, _ = args[1].(string)
	}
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
	full, core := newServers(manager, files, artifactManager, c)
	streamHandler := mcp.NewStreamableHTTPHandler(
		pickServer(full, core),
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true},
	)

	mcpHandler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("tools") == "all" {
			req = req.WithContext(context.WithValue(req.Context(), fullCatalogKey{}, true))
		}
		streamHandler.ServeHTTP(w, req)
	})

	return mcptransport.Mux(Version, authenticator, artifactManager, mcpHandler, cardlane.Describe(manager.Database(), Version), train.Describe(manager.Database(), Version)), mcpHandler
}

func newServicesFromEnv() (*jobs.Manager, *filesystem.Service, *workflowCoordinator, func(), error) {
	manager, files, stopServices, err := serverruntime.NewFromEnvironment()
	if err != nil {
		return nil, nil, nil, nil, err
	}
	logger := manager.AuditLogger()
	coordinator := newWorkflowCoordinator(manager)
	coordinator.leases.MaintainManaged(manager, coordinator.deploys)
	settleEffects := effectreconcile.Maintenance(idempotency.NewWithDatabase(filepath.Join(filepath.Dir(manager.StateDir()), "idempotency"), manager.Database()), haprovider.New().ObserveBackup)
	stopMaintenance := startWorkflowMaintenance(10*time.Second, func() error { return errors.Join(coordinator.Maintain(), settleEffects()) }, func(err error) {
		_ = logger.Log(audit.Event{Type: "workflow_maintenance", Result: err.Error()})
	})
	stopSelfHeal := coordinator.selfHeal.Start(func(err error) {
		_ = logger.Log(audit.Event{Type: "self_heal_pass", Result: err.Error()})
	})
	stopExecutorHeal := func() {}
	if brokerclient.Enabled() {
		stopExecutorHeal = startExecutorSelfHeal(3*time.Minute, 15*time.Minute, executorSelfHealPass, func(n int, err error) {
			if err != nil {
				_ = logger.Log(audit.Event{Type: "executor_self_heal", Result: err.Error()})
			} else if n > 0 {
				_ = logger.Log(audit.Event{Type: "executor_self_heal", Result: fmt.Sprintf("fenced %d proven-abandoned permits", n)})
			}
		})
	}
	stop := func() {
		stopExecutorHeal()
		stopSelfHeal()
		if err := stopMaintenance(5 * time.Second); err != nil {
			_ = logger.Log(audit.Event{Type: "workflow_maintenance_shutdown", Result: err.Error()})
		}
		stopServices()
	}
	return manager, files, coordinator, stop, nil
}

func requireLoopbackAddr(addr string) error { return mcptransport.RequireLoopbackAddr(addr) }

// rawJSONSchemas describes embedded raw JSON as any JSON value.
var rawJSONSchemas = tooldef.RawJSONSchemas
