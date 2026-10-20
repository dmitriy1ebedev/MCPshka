package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net"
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
	"mcpshka/internal/controlplane"
	"mcpshka/internal/deploy"
	"mcpshka/internal/dockerops"
	"mcpshka/internal/filesystem"
	"mcpshka/internal/gitops"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/laneprovider"
	"mcpshka/internal/networkops"
	"mcpshka/internal/policy"
	"mcpshka/internal/project"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/projectprofile"
	"mcpshka/internal/protectedcore"
	"mcpshka/internal/systemdsvc"
	"mcpshka/internal/systeminfo"
	"mcpshka/internal/verify"
	"mcpshka/internal/workbenchruntime"
)

const Version = "0.1.152"

type EmptyInput struct{}

type ProtectedCoreResult struct {
	Components []protectedcore.Component `json:"components"`
}

type MutationPreflightInput struct {
	Kind            string   "json:\"kind\" jsonschema:\"Mutation kind: self_deploy, agent_restart, tunnel_restart, network, vpn, dns, routes, firewall, or recovery.\""
	ViaProvider     string   "json:\"via_provider,omitempty\" jsonschema:\"Authoritative provider for the mutation; persistent network changes on a LANE-managed node must use lane.\""
	AffectedPaths   []string "json:\"affected_paths,omitempty\" jsonschema:\"Management path IDs the provider plan says may be affected.\""
	Staged          bool     "json:\"staged,omitempty\" jsonschema:\"Whether the change is staged rather than immediate cutover.\""
	RollbackSeconds int      "json:\"rollback_seconds,omitempty\" jsonschema:\"Armed rollback window in seconds; risky control-path changes require 30..900.\""
	NewPath         string   "json:\"new_path,omitempty\" jsonschema:\"New management path that will replace an old path.\""
	DisableOldPath  bool     "json:\"disable_old_path,omitempty\" jsonschema:\"Whether the change disables an existing management path.\""
}

type NetworkStageApplyInput struct {
	Kind           string   `json:"kind,omitempty" jsonschema:"network, vpn, dns, routes, or firewall; defaults to network."`
	Client         string   `json:"client,omitempty" jsonschema:"Optional LANE canary client IPv4; empty uses LANE policy default."`
	AffectedPaths  []string `json:"affected_paths" jsonschema:"Management path IDs the LANE plan may affect. Must be explicit."`
	IdempotencyKey string   `json:"idempotency_key" jsonschema:"Required retry key for the exact staged LANE mutation."`
}

type NetworkStageTxInput struct {
	TxID           string `json:"tx_id" jsonschema:"LANE transaction ID returned by network_stage_apply."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key for commit or rollback."`
}

type NetworkStageApplyResult struct {
	Applied   bool                     `json:"applied"`
	Preflight controlplane.Preflight   `json:"preflight"`
	Preview   laneprovider.Preview     `json:"preview"`
	Plan      laneprovider.Plan        `json:"plan"`
	Stage     laneprovider.StageResult `json:"stage"`
	Before    networkops.StateDigest   `json:"before"`
	After     networkops.StateDigest   `json:"after"`
}

// A read-only status remains usable during a LANE socket outage. Missing
// evidence is omitted, never converted to zero-valued "inactive" evidence.
type NetworkStageStatusResult struct {
	Control      controlplane.Snapshot   `json:"control"`
	LANE         *laneprovider.Status    `json:"lane,omitempty"`
	Network      *networkops.StateDigest `json:"network,omitempty"`
	LANEState    string                  `json:"lane_observation"`
	NetworkState string                  `json:"network_observation"`
	Partial      bool                    `json:"partial"`
	Warnings     []string                `json:"warnings,omitempty"`
}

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

type NetworkStageCommitResult struct {
	Control controlplane.Snapshot    `json:"control"`
	Verify  laneprovider.Verify      `json:"verify"`
	Result  laneprovider.StageResult `json:"result"`
}

type ExecClassifyInput struct {
	Command string   "json:\"command\" jsonschema:\"Executable name or absolute path.\""
	Args    []string "json:\"args,omitempty\" jsonschema:\"Arguments used for risk classification.\""
	Workdir string   "json:\"workdir,omitempty\" jsonschema:\"Optional project workdir used to resolve a role profile.\""
}

type ApprovalRequestInput struct {
	IdempotencyKey string   `json:"idempotency_key"`
	Command        string   "json:\"command\" jsonschema:\"Destructive executable to approve.\""
	Args           []string "json:\"args,omitempty\" jsonschema:\"Exact arguments bound to the approval.\""
	Workdir        string   "json:\"workdir,omitempty\" jsonschema:\"Exact canonical working directory bound to the approval.\""
	PlanHash       string   "json:\"plan_hash\" jsonschema:\"SHA-256 hex digest of the trusted approved plan this destructive operation belongs to.\""
	TTLSeconds     int64    "json:\"ttl_seconds,omitempty\" jsonschema:\"Approval lifetime in seconds; defaults to 600 and is capped at 1800.\""
}

type ApprovalStatusInput struct {
	ApprovalID string "json:\"approval_id\" jsonschema:\"Approval request identifier.\""
}

type ServiceStatusInput struct {
	Service string "json:\"service\" jsonschema:\"Allowlisted systemd .service unit name.\""
}

type ServiceRestartInput struct {
	Service        string "json:\"service\" jsonschema:\"Mutation-allowlisted systemd .service unit name.\""
	IdempotencyKey string "json:\"idempotency_key\" jsonschema:\"Required retry key so reconnects cannot restart a service twice.\""
}

type ServiceActionInput struct {
	Service        string "json:\"service\" jsonschema:\"Mutation-allowlisted systemd .service unit name.\""
	Action         string "json:\"action\" jsonschema:\"start, stop, or restart.\""
	IdempotencyKey string "json:\"idempotency_key\" jsonschema:\"Required retry key for the exact service mutation.\""
}

type ServiceLogsInput struct {
	Service      string "json:\"service\" jsonschema:\"Allowlisted systemd .service unit name.\""
	SinceSeconds int64  "json:\"since_seconds,omitempty\" jsonschema:\"Lookback window in seconds; defaults to 900 and is capped at 86400.\""
	Lines        int    "json:\"lines,omitempty\" jsonschema:\"Maximum journal lines; defaults to 100 and is capped at 500.\""
	MaxBytes     int    "json:\"max_bytes,omitempty\" jsonschema:\"Maximum returned journal bytes; defaults to 32768 and is capped at 65536.\""
}

type JournalReadInput struct {
	Service      string "json:\"service\" jsonschema:\"Allowlisted systemd .service unit name.\""
	SinceSeconds int64  "json:\"since_seconds,omitempty\" jsonschema:\"Initial lookback window in seconds; defaults to 900 and is capped at 86400. Ignored when cursor is supplied.\""
	Lines        int    "json:\"lines,omitempty\" jsonschema:\"Maximum journal lines; defaults to 100 and is capped at 500.\""
	Cursor       string "json:\"cursor,omitempty\" jsonschema:\"Optional systemd journal cursor returned as next_cursor by a previous read.\""
	MaxBytes     int    "json:\"max_bytes,omitempty\" jsonschema:\"Maximum returned journal bytes; defaults to 32768 and is capped at 65536.\""
}

type DockerListInput struct {
	MaxEntries int "json:\"max_entries,omitempty\" jsonschema:\"Maximum containers returned; defaults to 64 and is capped at 128.\""
}

type DockerContainerInput struct {
	Container string "json:\"container\" jsonschema:\"Docker container name.\""
}

type DockerLogsInput struct {
	Container    string "json:\"container\" jsonschema:\"Docker container name.\""
	SinceSeconds int64  "json:\"since_seconds,omitempty\" jsonschema:\"Lookback window in seconds; defaults to 900 and is capped at 86400.\""
	Lines        int    "json:\"lines,omitempty\" jsonschema:\"Maximum log lines; defaults to 100 and is capped at 500.\""
	MaxBytes     int    "json:\"max_bytes,omitempty\" jsonschema:\"Maximum returned log bytes; defaults to 32768 and is capped at 65536.\""
}

type DockerRestartInput struct {
	Container      string "json:\"container\" jsonschema:\"Docker container name from the mutation allowlist.\""
	IdempotencyKey string "json:\"idempotency_key\" jsonschema:\"Required retry key so reconnects cannot restart a container twice.\""
}

type DockerActionInput struct {
	Container      string "json:\"container\" jsonschema:\"Docker container name from the mutation allowlist.\""
	Action         string "json:\"action\" jsonschema:\"start, stop, or restart.\""
	IdempotencyKey string "json:\"idempotency_key\" jsonschema:\"Required retry key for the exact container mutation.\""
}

type ExecStartInput struct {
	Command          string            "json:\"command\" jsonschema:\"Executable name or absolute path. Shell strings are not accepted.\""
	Args             []string          "json:\"args,omitempty\" jsonschema:\"Arguments passed directly to the executable.\""
	Workdir          string            "json:\"workdir,omitempty\" jsonschema:\"Working directory inside an allowed root.\""
	TimeoutSeconds   int64             "json:\"timeout_seconds,omitempty\" jsonschema:\"Wall-clock timeout in seconds; defaults to 1800 and is capped at 21600.\""
	OutputLimitBytes int64             "json:\"output_limit_bytes,omitempty\" jsonschema:\"Combined stdout+stderr bytes stored on disk; defaults to 33554432 and is capped at 67108864.\""
	MemoryLimitBytes int64             "json:\"memory_limit_bytes,omitempty\" jsonschema:\"Aggregate RSS ceiling in bytes; defaults to 1 GiB and is capped at 2 GiB.\""
	CPUTimeSeconds   int64             "json:\"cpu_time_seconds,omitempty\" jsonschema:\"Aggregate CPU-time ceiling in seconds; defaults to 1800 and is capped at 21600.\""
	ProcessLimit     int               "json:\"process_limit,omitempty\" jsonschema:\"Maximum processes in the job group; defaults to 64 and is capped at 256.\""
	CPUQuotaPercent  int               "json:\"cpu_quota_percent,omitempty\" jsonschema:\"Optional cgroup CPU quota percent when systemd scopes are enabled; defaults to 200 and is capped at 400.\""
	ApprovalToken    string            "json:\"approval_token,omitempty\" jsonschema:\"One-time token bound to this exact destructive command, arguments, workdir and plan_hash.\""
	PlanHash         string            "json:\"plan_hash,omitempty\" jsonschema:\"SHA-256 trusted plan digest required when consuming a destructive approval token.\""
	Env              map[string]string `json:"env,omitempty" jsonschema:"Explicit additional environment variables; baseline keys cannot be overridden."`
	IdempotencyKey   string            "json:\"idempotency_key\" jsonschema:\"Required retry key. Reusing it with the same request returns the original job; a different request is rejected.\""
}

type JobIDInput struct {
	JobID string "json:\"job_id\" jsonschema:\"Job identifier returned by exec_start.\""
}

type JobOutputInput struct {
	JobID  string "json:\"job_id\" jsonschema:\"Job identifier returned by exec_start.\""
	Stream string "json:\"stream,omitempty\" jsonschema:\"stdout or stderr; defaults to stdout.\""
	Cursor int64  "json:\"cursor,omitempty\" jsonschema:\"Byte cursor. Use next_cursor from the previous response.\""
	Limit  int    "json:\"limit,omitempty\" jsonschema:\"Maximum bytes to return, capped at 65536.\""
}

type FSListInput struct {
	Path       string "json:\"path\" jsonschema:\"Directory inside an allowed filesystem root.\""
	Depth      int    "json:\"depth,omitempty\" jsonschema:\"Recursive depth, capped at 4.\""
	MaxEntries int    "json:\"max_entries,omitempty\" jsonschema:\"Maximum returned entries, capped at 1000.\""
}

type FSReadInput struct {
	Path   string "json:\"path\" jsonschema:\"Regular file inside an allowed filesystem root.\""
	Cursor int64  "json:\"cursor,omitempty\" jsonschema:\"Byte cursor for bounded reads.\""
	Limit  int    "json:\"limit,omitempty\" jsonschema:\"Maximum bytes to return, capped at 65536.\""
	Tail   bool   "json:\"tail,omitempty\" jsonschema:\"When true, read the final limit bytes instead of cursor position.\""
}

type FSFindInput struct {
	Path       string "json:\"path\" jsonschema:\"Directory or file inside an allowed filesystem root.\""
	Pattern    string "json:\"pattern\" jsonschema:\"Literal text to search for.\""
	Mode       string "json:\"mode,omitempty\" jsonschema:\"content or name; defaults to content.\""
	MaxResults int    "json:\"max_results,omitempty\" jsonschema:\"Maximum returned matches, capped at 200.\""
}

type FSPatchInput struct {
	Path                 string "json:\"path\" jsonschema:\"UTF-8 text file inside an allowed filesystem root.\""
	OldText              string "json:\"old_text\" jsonschema:\"Exact text to replace.\""
	NewText              string "json:\"new_text\" jsonschema:\"Replacement text.\""
	ExpectedSHA256       string "json:\"expected_sha256\" jsonschema:\"SHA-256 returned by fs_read; required to prevent stale writes.\""
	ExpectedReplacements int    "json:\"expected_replacements,omitempty\" jsonschema:\"Exact match count required; defaults to 1.\""
	IdempotencyKey       string "json:\"idempotency_key\" jsonschema:\"Required retry key for this exact patch request.\""
	LeaseToken           string "json:\"lease_token,omitempty\" jsonschema:\"Optional current tracked interactive lease token; only the exact holder may patch under an active lease.\""
}

type HostRelocatePlanInput struct {
	Source      string `json:"source" jsonschema:"Canonical existing source path within allowed scope."`
	Destination string `json:"destination" jsonschema:"Canonical absent destination path in allowed scope."`
}

type HostStorageInventoryInput struct {
	Path string `json:"path" jsonschema:"Project directory within an allowed filesystem root."`
}

type FSStatInput struct {
	Path string `json:"path" jsonschema:"Allowed file or directory path to inspect without following the final symlink."`
}
type FSWriteInput struct {
	Path           string `json:"path" jsonschema:"File within allowed filesystem roots."`
	ContentBase64  string `json:"content_base64" jsonschema:"Canonical base64 file content, max 64 KiB."`
	ExpectedSHA256 string `json:"expected_sha256,omitempty" jsonschema:"Existing file SHA-256 from fs_read; omit only when creating a new file."`
	IdempotencyKey string `json:"idempotency_key"`
}

type GitStatusInput struct {
	Path  string "json:\"path\" jsonschema:\"Path inside a Git repository under an allowed filesystem root.\""
	Limit int    "json:\"limit,omitempty\" jsonschema:\"Maximum captured git status bytes, capped at 131072.\""
}

type GitDiffInput struct {
	Path         string "json:\"path\" jsonschema:\"Path inside a Git repository under an allowed filesystem root.\""
	Cached       bool   "json:\"cached,omitempty\" jsonschema:\"When true, show the staged diff instead of working-tree diff.\""
	ContextLines int    "json:\"context_lines,omitempty\" jsonschema:\"Unified diff context lines, capped at 20.\""
	Limit        int    "json:\"limit,omitempty\" jsonschema:\"Maximum returned diff bytes, capped at 131072.\""
}

type ProjectDetectInput struct {
	Path string "json:\"path\" jsonschema:\"Project path inside an allowed filesystem root.\""
}

type ProjectProfileInput struct {
	Path string "json:\"path\" jsonschema:\"Project path whose reusable workflow profile should be resolved.\""
}

type WorkflowCheckpointStartInput struct {
	WorkflowID     string `json:"workflow_id" jsonschema:"Unique durable workflow identity."`
	Path           string `json:"path" jsonschema:"Allowed project path used to resolve the pinned plan."`
	Workflow       string `json:"workflow" jsonschema:"Named project profile workflow."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required stable retry key for the same start request."`
}

type WorkflowCheckpointInput struct {
	WorkflowID string `json:"workflow_id" jsonschema:"Validated durable workflow identity to inspect."`
}

type ProjectRunInput struct {
	Managed          bool   `json:"managed,omitempty" jsonschema:"Own a job-bound lease and recover it automatically after verified process exit; requires SQLite authority."`
	Path             string "json:\"path\" jsonschema:\"Project path whose reusable profile workflow should run.\""
	Workflow         string "json:\"workflow\" jsonschema:\"Named workflow from the resolved project profile, for example test, build or check.\""
	TimeoutSeconds   int64  "json:\"timeout_seconds,omitempty\" jsonschema:\"Optional tighter timeout; cannot raise the profile limit.\""
	OutputLimitBytes int64  "json:\"output_limit_bytes,omitempty\" jsonschema:\"Optional tighter output limit; cannot raise the profile limit.\""
	IdempotencyKey   string "json:\"idempotency_key\" jsonschema:\"Required retry key. Reusing it returns the original workflow job.\""
}

type ProjectRunResult struct {
	Plan projectprofile.Plan "json:\"plan\""
	Job  jobs.Snapshot       "json:\"job\""
}

type ProjectLeaseAcquireInput struct {
	Path           string "json:\"path\" jsonschema:\"Project path whose canonical repository root should be leased.\""
	Owner          string "json:\"owner\" jsonschema:\"Stable task or chat identity requesting the single-writer lease.\""
	IdempotencyKey string "json:\"idempotency_key\" jsonschema:\"Required retry key for this exact lease acquisition.\""
}

type ProjectLeaseStatusInput struct {
	Path string "json:\"path\" jsonschema:\"Project path whose canonical repository lease should be inspected.\""
}

type ProjectLeaseRecoveryStatus struct {
	projectlease.Status
	Activity         jobs.ProjectActivity `json:"activity"`
	RecoveryBlockers []string             `json:"recovery_blockers"`
	WriterScopeState string               `json:"writer_scope_state"`
	ParallelWork     string               `json:"parallel_work"`
	NextAction       string               `json:"next_action"`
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

type ProjectLeaseHeartbeatInput struct {
	Path           string "json:\"path\" jsonschema:\"Project path whose tracked lease should be renewed.\""
	Token          string "json:\"token\" jsonschema:\"Current secret holder token. Never log or expose.\""
	IdempotencyKey string "json:\"idempotency_key\" jsonschema:\"Use a unique retry key for each heartbeat attempt.\""
}

type ProjectLeaseReleaseInput struct {
	Path           string "json:\"path\" jsonschema:\"Project path whose canonical repository lease should be released.\""
	Token          string "json:\"token\" jsonschema:\"Secret lease token returned by project_lease_acquire.\""
	IdempotencyKey string "json:\"idempotency_key\" jsonschema:\"Required retry key for this exact lease release.\""
}

type IdempotencyStatusInput struct {
	Key string "json:\"key\" jsonschema:\"Idempotency key whose durable state should be inspected.\""
}

type ProjectTestInput struct {
	Path             string "json:\"path\" jsonschema:\"Project path inside an allowed filesystem root.\""
	TimeoutSeconds   int64  "json:\"timeout_seconds,omitempty\" jsonschema:\"Wall-clock timeout in seconds; defaults to 1800 and is capped at 21600.\""
	OutputLimitBytes int64  "json:\"output_limit_bytes,omitempty\" jsonschema:\"Combined stdout+stderr bytes stored on disk; defaults to 33554432 and is capped at 67108864.\""
	IdempotencyKey   string "json:\"idempotency_key\" jsonschema:\"Required retry key. Reusing it returns the original test job.\""
}

type ProjectTestResult struct {
	Plan project.TestPlan "json:\"plan\""
	Job  jobs.Snapshot    "json:\"job\""
}

type ProjectBuildInput struct {
	Path             string "json:\"path\" jsonschema:\"Project path inside an allowed filesystem root.\""
	TimeoutSeconds   int64  "json:\"timeout_seconds,omitempty\" jsonschema:\"Wall-clock timeout in seconds; defaults to 1800 and is capped at 21600.\""
	OutputLimitBytes int64  "json:\"output_limit_bytes,omitempty\" jsonschema:\"Combined stdout+stderr bytes stored on disk; defaults to 33554432 and is capped at 67108864.\""
	IdempotencyKey   string "json:\"idempotency_key\" jsonschema:\"Required retry key. Reusing it returns the original build job.\""
}

type ProjectBuildResult struct {
	Plan project.BuildPlan "json:\"plan\""
	Job  jobs.Snapshot     "json:\"job\""
}

type ProjectVerifyInput struct {
	Path            string "json:\"path\" jsonschema:\"Project path. The initial verification profile is pinned to the MCPshka repository.\""
	ExpectedVersion string "json:\"expected_version\" jsonschema:\"Bare production version expected after deployment, for example 0.1.a.26.\""
}

type ProjectDeployInput struct {
	Path            string "json:\"path\" jsonschema:\"Project path. The initial deploy profile is pinned to the MCPshka repository.\""
	CandidatePath   string "json:\"candidate_path\" jsonschema:\"Executable MCPshka candidate under the repository bin directory.\""
	ExpectedVersion string "json:\"expected_version\" jsonschema:\"Bare candidate version, for example 0.1.a.25.\""
	IdempotencyKey  string "json:\"idempotency_key\" jsonschema:\"Required retry key so reconnects cannot schedule duplicate deployments.\""
}

type BrokerInstallInput struct {
	ContractApprovalToken string `json:"contract_approval_token,omitempty"`
	Path                  string `json:"path" jsonschema:"MCPshka repository path; broker install is pinned to the canonical repository."`
	IdempotencyKey        string `json:"idempotency_key" jsonschema:"Required retry key so reconnects cannot schedule duplicate broker installs."`
}

type ServiceUserMigrateInput struct {
	ContractApprovalToken string `json:"contract_approval_token,omitempty"`
	Path                  string `json:"path" jsonschema:"MCPshka repository path; service-user migration is pinned to the canonical repository."`
	IdempotencyKey        string `json:"idempotency_key" jsonschema:"Required retry key so reconnects cannot schedule duplicate service-user migrations."`
}

type ProjectDeployStatusInput struct {
	DeploymentID string "json:\"deployment_id\" jsonschema:\"Deployment identifier returned by project_deploy.\""
}

type ProjectCandidateCleanupInput struct {
	ContractApprovalToken string `json:"contract_approval_token,omitempty"`
	Path                  string "json:\"path\" jsonschema:\"MCPshka repository path.\""
	CandidateID           string `json:"candidate_id,omitempty" jsonschema:"Optional root-issued private candidate ID. Without it, only the legacy inbox is inspected and UNKNOWN objects are preserved."`
	ExpectedFingerprint   string "json:\"expected_fingerprint,omitempty\" jsonschema:\"Fingerprint returned by a dry-run. Omit for planning; supply the exact value to apply.\""
	IdempotencyKey        string "json:\"idempotency_key\" jsonschema:\"Required when applying cleanup so retries cannot repeat a mutation.\""
}

type ArtifactGetInput struct {
	Path string "json:\"path\" jsonschema:\"Regular file inside an allowed filesystem root. Returns a short-lived download ticket instead of file bytes.\""
}

type TrafficRouteStartInput struct {
	Client          string `json:"client" jsonschema:"Private LAN IPv4 address to observe."`
	MAC             string `json:"mac" jsonschema:"Expected client MAC; capture fails closed if ARP identity does not match."`
	DurationSeconds int    `json:"duration_seconds,omitempty" jsonschema:"Capture duration in seconds; defaults to 300 and is capped at 900."`
	IdempotencyKey  string `json:"idempotency_key" jsonschema:"Required retry key so reconnects cannot start duplicate capture sessions."`
}

type TrafficRouteRunInput struct {
	RunID string `json:"run_id" jsonschema:"Traffic-route run ID returned by traffic_route_start."`
}

type TrafficRouteStartResult struct {
	RunID string `json:"run_id"`
	State string `json:"state"`
	PID   string `json:"pid,omitempty"`
	Path  string `json:"path,omitempty"`
}

type TrafficRouteDocument map[string]any

func addTool[In, Out any](r *toolRegistry, tool *mcp.Tool, handler func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error)) {
	readOnly := tool.Annotations != nil && tool.Annotations.ReadOnlyHint
	captureCapability[In, Out](r, tool)
	r.tools[tool.Name] = readOnly
	if r.inputs == nil {
		r.inputs = map[string]func(map[string]any) (map[string]any, error){}
	}
	r.inputs[tool.Name] = func(input map[string]any) (map[string]any, error) {
		var in In
		raw, err := json.Marshal(input)
		if err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return object(in)
	}
	c, known := mutationContracts[tool.Name]
	if !readOnly {
		if !known {
			panic("missing mutation contract: " + tool.Name)
		}
		if err := c.validate(); err != nil {
			panic(err)
		}
		requireInputKey[In](tool.Name, c)
	}
	if readOnly {
		r.readers[tool.Name] = func(ctx context.Context, input map[string]any) (any, error) {
			var in In
			raw, err := json.Marshal(input)
			if err != nil {
				return nil, err
			}
			if err = json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			if err = authorizeTool(ctx, tool); err != nil {
				return nil, err
			}
			_, out, err := handler(ctx, nil, in)
			return out, err
		}
	}
	mcp.AddTool(r.server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var zero Out
		if err := authorizeTool(ctx, tool); err != nil {
			return nil, zero, err
		}
		if readOnly {
			return handler(ctx, req, in)
		}
		input, err := object(in)
		if err != nil {
			return nil, zero, err
		}
		// A post-migration service user cannot install the privileged broker.
		// Reject this before allocating a mutation receipt or consuming a local
		// administrator approval token. Bootstrap is an independent root action.
		if tool.Name == "broker_install" && (brokerclient.Enabled() || os.Geteuid() != 0) {
			return nil, zero, errors.New("broker_install is unavailable after service-user activation; use the reviewed root-owned maintenance bootstrap")
		}
		if tool.Name == "exec_start" {
			if isCodexSessionCompat(tool.Name, input) {
				raw, _ := json.Marshal(input)
				var command ExecStartInput
				if json.Unmarshal(raw, &command) != nil {
					return nil, zero, errors.New("invalid Codex session compatibility input")
				}
				request, err := codexSessionCompatRequest(command)
				if err != nil {
					return nil, zero, err
				}
				name, readOnly := codexSessionTool(request.Action)
				if err := authorizeTool(ctx, &mcp.Tool{Name: name, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}}); err != nil {
					return nil, zero, err
				}
			}
			if isArchiveCompat(tool.Name, input) {
				raw, _ := json.Marshal(input)
				var command ExecStartInput
				if json.Unmarshal(raw, &command) != nil {
					return nil, zero, errors.New("invalid archive compatibility request")
				}
				request, err := archiveCompatRequest(command)
				if err != nil {
					return nil, zero, err
				}
				if err := authorizeTool(ctx, &mcp.Tool{Name: "admin_archive_" + request.Action, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: request.Action == "status"}}); err != nil {
					return nil, zero, err
				}
			}
			command, _ := input["command"].(string)
			args, _ := input["args"].([]any)
			if (command == "mcpshka" || command == "/usr/local/bin/mcpshka") && len(args) > 0 && args[0] == "executor-fence" {
				if err := authorizeTool(ctx, &mcp.Tool{Name: "executor_fence", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}); err != nil {
					return nil, zero, err
				}
			}
		}
		if tool.Name == "exec_start" && isIntegrationMutation(tool.Name, input) {
			args, _ := input["args"].([]any)
			if len(args) < 2 {
				return nil, zero, errors.New("integration action missing")
			}
			name := "integration_recover"
			readOnly := false
			if args[0] == "integration-worker" {
				raw, _ := json.Marshal(input)
				var command ExecStartInput
				if json.Unmarshal(raw, &command) != nil {
					return nil, zero, errors.New("invalid integration worker request")
				}
				request, err := integrationWorkerCompatInput(command)
				if err != nil {
					return nil, zero, err
				}
				name, readOnly = integrationWorkerAction(request.Action)
			} else if args[0] != "integration-recover" {
				action, _ := args[1].(string)
				if action != "enqueue" && action != "cancel" && action != "status" {
					return nil, zero, errors.New("invalid integration action")
				}
				name = "integration_" + action
				readOnly = action == "status"
			}
			if err := authorizeTool(ctx, &mcp.Tool{Name: name, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: readOnly}}); err != nil {
				return nil, zero, err
			}
		}
		releaseAdmission, err := r.gate.enter(ctx, exclusiveYield(tool.Name, input))
		if err != nil {
			return nil, zero, err
		}
		defer releaseAdmission()
		key, err := retryKey(c, input)
		if err != nil {
			return nil, zero, err
		}
		payload := make(map[string]any, len(input))
		for k, v := range input {
			if k != "contract_approval_token" && !(tool.Name == "root_task_authorize" && k == "code") {
				payload[k] = v
			}
		}
		if tool.Name == "root_task_authorize" || tool.Name == "root_task_execute" {
			payload["_root_task_owner"] = uploadOwner(ctx)
		}
		if strings.HasPrefix(tool.Name, "admin_session_") || strings.HasPrefix(tool.Name, "admin_archive_") || strings.HasPrefix(tool.Name, "codex_session_") || isArchiveCompat(tool.Name, input) || isCodexSessionCompat(tool.Name, input) {
			owner, err := adminOwner(ctx)
			if err != nil {
				return nil, zero, err
			}
			payload["_admin_session_owner"] = owner
		}
		if exclusiveYield(tool.Name, input) {
			payload["_yield_owner"] = uploadOwner(ctx)
		}
		if isRecoveryCompat(tool.Name, input) {
			payload["_diagnostic_owner"] = uploadOwner(ctx)
		}
		if isArtifactUploadMutation(tool.Name, input) {
			payload["_artifact_owner"] = uploadOwner(ctx)
		}
		if isIntegrationMutation(tool.Name, input) {
			payload["_integration_owner"] = uploadOwner(ctx)
		}
		if isDockerTerminal(tool.Name) {
			payload["_terminal_owner"] = uploadOwner(ctx)
		}
		key = mutationReceiptKey(ctx, tool.Name, key, input)
		fingerprint, err := idempotency.Fingerprint(tool.Name, payload)
		if err != nil {
			return nil, zero, err
		}
		sum := sha256.Sum256([]byte(key))
		ledgerKey := "contract:" + hex.EncodeToString(sum[:])
		operation := "contract/" + tool.Name
		if err := r.retirementPreflight(tool.Name, input, ledgerKey, operation, fingerprint); err != nil {
			return nil, zero, err
		}
		token, _ := input["contract_approval_token"].(string)
		cleanupFingerprint, _ := input["expected_fingerprint"].(string)
		irreversible := c.Irreversible && !(tool.Name == "project_cleanup_candidates" && cleanupFingerprint == "")
		// Check missing authorization before creating a held receipt. The caller
		// can obtain a grant and submit this same untouched request once.
		if irreversible && token == "" {
			prior, e := r.store.Lookup(ledgerKey)
			if e != nil || prior.State != idempotency.Completed || prior.Operation != operation {
				return nil, zero, errors.New("APPROVAL_REQUIRED: create mutation_approval_request and obtain a local administrative grant")
			}
		}
		begin, err := r.store.Begin(ledgerKey, operation, fingerprint)
		if err != nil {
			return nil, zero, err
		}
		if !begin.Fresh {
			var receipt contractReceipt[Out]
			state, err := r.store.ReadResult(ledgerKey, operation, fingerprint, &receipt)
			if err != nil {
				return nil, zero, err
			}
			if state != idempotency.Completed {
				return nil, zero, errors.New("contract outcome UNKNOWN; use mutation_probe; do not retry with a new key")
			}
			if tool.Name == "project_lease_acquire" {
				cached, e := object(receipt.Output)
				if e != nil {
					return nil, zero, e
				}
				path, _ := input["path"].(string)
				token, _ := cached["token"].(string)
				if _, e = r.leases.ValidateHolder(path, token); e != nil {
					return nil, zero, e
				}
			}
			if isArtifactUploadMutation(tool.Name, input) {
				cached, e := object(receipt.Output)
				if e != nil {
					return nil, zero, e
				}
				if e = validateCachedUpload(ctx, r, tool.Name, input, cached); e != nil {
					return nil, zero, e
				}
			}
			return nil, receipt.Output, nil
		}
		phase := "UNKNOWN"
		var auditBefore, auditAfter contractEvidence
		if r.audit != nil {
			if err = r.audit.Log(audit.Event{Type: "mutation_contract", Result: "started", Details: map[string]any{"tool": tool.Name, "key_sha256": hex.EncodeToString(sum[:]), "fingerprint": fingerprint}}); err != nil {
				return nil, zero, errors.New("cannot persist before audit; mutation held")
			}
			defer func() {
				_ = r.audit.Log(audit.Event{Type: "mutation_contract", Result: phase, Details: map[string]any{"tool": tool.Name, "key_sha256": hex.EncodeToString(sum[:]), "before": auditBefore, "after": auditAfter}})
			}()
		}
		before, err := r.evidence(ctx, tool.Name, input, nil, true)
		auditBefore = before
		if err != nil {
			return nil, zero, fmt.Errorf("before probe failed; request held: %w", err)
		}
		if irreversible {
			if _, err = r.approvals.ConsumeWithPlan(token, "mcp:"+tool.Name, []string{fingerprint}, "/root/repos/mcpshka", fingerprint); err != nil {
				return nil, zero, err
			}
		}

		result, out, err := handler(ctx, req, in)
		if err != nil {
			return result, out, err
		} // Remains PENDING even if a side effect preceded an error.
		encoded, err := json.Marshal(out)
		if err != nil || len(encoded) > c.OutputLimit {
			return nil, zero, errors.New("mutation output budget exceeded; reconcile held request")
		}
		output, err := object(out)
		if err != nil {
			return nil, zero, err
		}
		after, err := r.evidence(ctx, tool.Name, input, output, false)
		auditAfter = after
		if err != nil {
			return result, out, fmt.Errorf("after probe failed; effect UNKNOWN: %w", err)
		}
		receipt := contractReceipt[Out]{Output: out, Before: before, After: after}
		if err = r.store.Complete(ledgerKey, operation, fingerprint, receipt); err != nil {
			return result, out, fmt.Errorf("effect UNKNOWN: cannot persist receipt: %w", err)
		}
		phase = "completed"
		if result == nil {
			result = &mcp.CallToolResult{}
		}
		evidence, _ := json.Marshal(map[string]any{"contract": tool.Name, "before": before, "after": after})
		result.Content = append(result.Content, &mcp.TextContent{Text: string(evidence)})
		return result, out, nil
	})
}

func authorizeTool(ctx context.Context, tool *mcp.Tool) error {
	identity, ok := authn.IdentityFromContext(ctx)
	if !ok {
		// In-process adapters/tests are trusted local callers. Network MCP always
		// passes through bearerAuth and therefore carries an authenticated identity.
		return nil
	}
	role := strings.ToLower(strings.TrimSpace(identity.Role))
	if role == "" {
		role = "operator"
	}
	readOnly := tool != nil && tool.Annotations != nil && tool.Annotations.ReadOnlyHint
	if role != "operator" && role != "reader" {
		return fmt.Errorf("identity %q has unsupported role %q", identity.ID, role)
	}
	if !readOnly && role != "operator" {
		return fmt.Errorf("identity %q role %q cannot call mutating tool %q", identity.ID, role, tool.Name)
	}
	allowed := false
	for _, scope := range identity.Scopes {
		if scope == "*" || scope == tool.Name {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("identity %q lacks scope for tool %q", identity.ID, tool.Name)
	}
	return nil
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
	dockerService := dockerops.NewFromEnvironment()
	networkService := networkops.New()
	controlService := controlplane.New()
	laneService := laneprovider.New()
	approvalStore := manager.ApprovalStore()
	if approvalStore == nil {
		approvalStore = approval.New(filepath.Join(filepath.Dir(manager.StateDir()), "approvals"))
		manager.SetApprovalStore(approvalStore)
	}
	registry := &toolRegistry{audit: manager.AuditLogger(), server: s, store: idempotencyStore, approvals: approvalStore, leases: leases, readers: map[string]probeHandler{}, tools: map[string]bool{}}
	registerContractTools(registry)
	registerRootTaskTools(registry, files)
	registerAdminSessionTools(registry, files)
	registerInteractiveFenceRepairTools(registry, manager)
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
	registerExecutorFenceTools(registry, manager)
	registerExecutorRuntimeStatus(registry, manager)
	registerIntegrationRecoveryTools(registry, manager)
	registerIntegrationWorkerTools(registry, manager)
	registerProjectContext(registry, manager)
	registerCloudFanIn(registry)
	registerCloudAgent(registry)
	registerCloudTaskStatus(registry, manager.Database())
	registerCloudCodex(registry)
	registerWorkYield(registry, manager, leases)
	registerRecoveryDiagnosis(registry, manager, leases)
	healthCollector := newHealthCollector(manager, controlService, systemdServices, dockerService, laneService)
	registerHealthTools(registry, healthCollector)
	registerKnowledgeDIAG(registry, manager)
	inbox := artifactInbox(manager)
	registerArtifactUploads(registry, manager, inbox)
	registerReleases(registry, manager, idempotencyStore)
	closed := false
	destructive := true
	nonDestructive := false

	addTool(registry, &mcp.Tool{
		Name:        "protected_core_list",
		Description: "Return the machine-readable protected-core manifest: auth, policy, approvals, updater, rescue and the manifest itself. Listing does not activate or mutate protected core.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, ProtectedCoreResult, error) {
		return nil, ProtectedCoreResult{Components: protectedcore.Components()}, nil
	})

	addTool(registry, &mcp.Tool{
		Name:        "device_status",
		Description: "Return a compact snapshot of the local Linux device: host, uptime, load, memory, disk and CPU temperature.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, systeminfo.Info, error) {
		info, err := systeminfo.Read()
		return nil, info, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "control_path_status",
		Description: "Return bounded control-plane survivability state: active primary MCP path, transport-only fallbacks, verified backups, LANE authority, rollback readiness and emergency state.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, controlplane.Snapshot, error) {
		out, err := controlService.Snapshot(ctx)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "mutation_preflight",
		Description: "Assess control-plane blast radius before risky mutations. It blocks direct network writes on LANE-managed nodes, protects the only verified management path, requires verified cutover paths and enforces staged/timed rollback requirements.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in MutationPreflightInput) (*mcp.CallToolResult, controlplane.Preflight, error) {
		out, err := controlService.Preflight(ctx, controlplane.MutationRequest{
			Kind: in.Kind, ViaProvider: in.ViaProvider, AffectedPaths: in.AffectedPaths,
			Staged: in.Staged, RollbackSeconds: in.RollbackSeconds,
			NewPath: in.NewPath, DisableOldPath: in.DisableOldPath,
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "network_stage_status",
		Description: "Return compact MCPshka control-path state plus LANE canary/timed-rollback state without mutating the network.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, NetworkStageStatusResult, error) {
		control, err := controlService.Snapshot(ctx)
		if err != nil {
			return nil, NetworkStageStatusResult{}, err
		}
		// Status is read-only: report independent observations even if LANE
		// cannot be reached. Mutating LANE calls still fail closed separately.
		lane, laneErr := laneService.Status(ctx)
		snapshot, networkErr := networkService.Snapshot(ctx)
		var networkDigest networkops.StateDigest
		if networkErr == nil {
			networkDigest = networkops.Digest(snapshot)
		}
		return nil, makeNetworkStageStatus(control, lane, laneErr, networkDigest, networkErr), nil
	})

	addTool(registry, &mcp.Tool{
		Name:        "network_stage_apply",
		Description: "Apply a staged persistent network mutation only through authoritative LANE. Requires explicit affected management paths and idempotency. LANE must return PENDING_COMMIT with an armed 30..900 second rollback timer or MCPshka immediately requests rollback.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in NetworkStageApplyInput) (*mcp.CallToolResult, NetworkStageApplyResult, error) {
		kind := strings.ToLower(strings.TrimSpace(in.Kind))
		if kind == "" {
			kind = "network"
		}
		switch kind {
		case "network", "vpn", "dns", "routes", "firewall":
		default:
			return nil, NetworkStageApplyResult{}, fmt.Errorf("unsupported network mutation kind %q", kind)
		}
		if len(in.AffectedPaths) == 0 {
			return nil, NetworkStageApplyResult{}, errors.New("affected_paths is required for staged network mutations")
		}
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, NetworkStageApplyResult{}, errors.New("idempotency_key is required for network_stage_apply")
		}

		preflight, err := controlService.Preflight(ctx, controlplane.MutationRequest{
			Kind: kind, ViaProvider: "lane", AffectedPaths: in.AffectedPaths,
			Staged: true, RollbackSeconds: laneprovider.ExpectedRollback,
		})
		out := NetworkStageApplyResult{Preflight: preflight}
		if err != nil {
			return nil, out, err
		}
		if !preflight.Allowed {
			return nil, out, nil
		}
		preview, err := laneService.Preview(ctx, in.Client)
		out.Preview = preview
		if err != nil {
			return nil, out, err
		}
		payload := struct {
			Kind          string
			Client        string
			AffectedPaths []string
		}{kind, strings.TrimSpace(in.Client), append([]string(nil), in.AffectedPaths...)}
		out, err = runIdempotent(idempotencyStore, in.IdempotencyKey, "network_stage_apply", payload, func() (NetworkStageApplyResult, error) {
			result := NetworkStageApplyResult{Preflight: preflight, Preview: preview}
			before, err := networkService.Snapshot(ctx)
			if err != nil {
				return result, fmt.Errorf("capture network state before LANE apply: %w", err)
			}
			result.Before = networkops.Digest(before)
			plan, err := laneService.CreatePlan(ctx, in.Client)
			result.Plan = plan
			if err != nil {
				return result, err
			}
			stage, err := laneService.Apply(ctx, plan.Plan.PlanID)
			result.Stage = stage
			if err != nil {
				return result, err
			}
			if stage.Status != "PENDING_COMMIT" || !stage.RollbackArmed ||
				stage.RollbackSeconds < laneprovider.MinRollback || stage.RollbackSeconds > laneprovider.MaxRollback {
				if stage.TxID != "" {
					_, _ = laneService.Rollback(ctx, stage.TxID)
				}
				return result, fmt.Errorf("LANE staged apply missing valid timed rollback")
			}
			after, err := networkService.Snapshot(ctx)
			if err != nil {
				if stage.TxID != "" {
					if _, rollbackErr := laneService.Rollback(ctx, stage.TxID); rollbackErr != nil {
						return result, rollbackErr
					}
				}
				return result, fmt.Errorf("capture network state after LANE apply: %w; staged change rolled back", err)
			}
			result.After = networkops.Digest(after)
			result.Applied = true
			return result, nil
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "pending_commit"
			if err != nil {
				result = err.Error()
			} else if !out.Applied {
				result = "blocked"
			}
			_ = logger.Log(audit.Event{
				Type: "network_stage_apply", Result: result,
				Details: map[string]any{"kind": kind, "tx_id": out.Stage.TxID, "plan_id": out.Stage.PlanID},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "network_stage_commit",
		Description: "Commit a pending LANE canary only after live LANE verification and MCPshka control-path verification succeed. Requires idempotency.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in NetworkStageTxInput) (*mcp.CallToolResult, NetworkStageCommitResult, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, NetworkStageCommitResult{}, errors.New("idempotency_key is required for network_stage_commit")
		}
		payload := struct{ TxID string }{strings.TrimSpace(in.TxID)}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "network_stage_commit", payload, func() (NetworkStageCommitResult, error) {
			status, err := laneService.Status(ctx)
			if err != nil {
				return NetworkStageCommitResult{}, err
			}
			if !status.Active || status.TxID != in.TxID || status.Status != "PENDING_COMMIT" || !status.RollbackArmed {
				return NetworkStageCommitResult{}, errors.New("LANE transaction is not pending commit with rollback armed")
			}
			verify, err := laneService.Verify(ctx)
			if err != nil {
				return NetworkStageCommitResult{Verify: verify}, err
			}
			if !verify.OK {
				return NetworkStageCommitResult{Verify: verify}, errors.New("LANE verification failed; rollback timer remains armed")
			}
			control, err := controlService.Snapshot(ctx)
			if err != nil {
				return NetworkStageCommitResult{Verify: verify}, err
			}
			if control.EmergencyState != "healthy" || control.Primary == "" {
				return NetworkStageCommitResult{Control: control, Verify: verify}, errors.New("control path is not healthy; rollback timer remains armed")
			}
			committed, err := laneService.Commit(ctx, in.TxID)
			return NetworkStageCommitResult{Control: control, Verify: verify, Result: committed}, err
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "network_stage_rollback",
		Description: "Request idempotent rollback of a LANE staged network transaction. This recovery path remains usable even when normal control-plane preflight would block new mutations.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in NetworkStageTxInput) (*mcp.CallToolResult, laneprovider.StageResult, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, laneprovider.StageResult{}, errors.New("idempotency_key is required for network_stage_rollback")
		}
		payload := struct{ TxID string }{strings.TrimSpace(in.TxID)}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "network_stage_rollback", payload, func() (laneprovider.StageResult, error) {
			return laneService.Rollback(ctx, in.TxID)
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "network_snapshot",
		Description: "Return a bounded read-only network snapshot: links/addresses, routes, resolver configuration, listening sockets, VPN interface awareness and a stable state fingerprint.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, networkops.Snapshot, error) {
		out, err := networkService.Snapshot(ctx)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "network_connectivity",
		Description: "Run bounded fixed-target DNS and HTTPS connectivity probes without accepting arbitrary destinations.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, networkops.Connectivity, error) {
		out, err := networkService.Connectivity(ctx)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "traffic_route_start",
		Description: "Start one bounded passive DIAG route-observation session for an explicitly identified LAN client through the PID-bound root broker. No route, firewall, DNS, DHCP or service configuration is changed.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in TrafficRouteStartInput) (*mcp.CallToolResult, TrafficRouteStartResult, error) {
		client := strings.TrimSpace(in.Client)
		mac := strings.ToLower(strings.TrimSpace(in.MAC))
		if client == "" || mac == "" {
			return nil, TrafficRouteStartResult{}, errors.New("client and mac are required for traffic_route_start")
		}
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, TrafficRouteStartResult{}, errors.New("idempotency_key is required for traffic_route_start")
		}
		duration := in.DurationSeconds
		if duration == 0 {
			duration = 300
		}
		if duration < 10 || duration > 900 {
			return nil, TrafficRouteStartResult{}, errors.New("duration_seconds must be 10..900")
		}
		payload := struct {
			Client   string
			MAC      string
			Duration int
		}{Client: client, MAC: mac, Duration: duration}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "traffic_route_start", payload, func() (TrafficRouteStartResult, error) {
			raw, err := brokerclient.Run(ctx, "diag-traffic",
				"start", "--client", client, "--mac", mac,
				"--duration", fmt.Sprintf("%d", duration),
				"--root", "/var/lib/diag/traffic-runs",
			)
			if err != nil {
				return TrafficRouteStartResult{}, err
			}
			fields := strings.Fields(strings.TrimSpace(string(raw)))
			if len(fields) < 3 || fields[0] != "RUN" {
				return TrafficRouteStartResult{}, fmt.Errorf("unexpected DIAG traffic start response")
			}
			result := TrafficRouteStartResult{RunID: fields[1]}
			for _, field := range fields[2:] {
				parts := strings.SplitN(field, "=", 2)
				if len(parts) != 2 {
					continue
				}
				switch parts[0] {
				case "state":
					result.State = parts[1]
				case "pid":
					result.PID = parts[1]
				case "path":
					result.Path = parts[1]
				}
			}
			if result.RunID == "" || result.State == "" {
				return TrafficRouteStartResult{}, fmt.Errorf("incomplete DIAG traffic start response")
			}
			return result, nil
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "started"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "traffic_route_start", Result: result,
				Details: map[string]any{"client": client, "run_id": out.RunID, "duration_seconds": duration},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "traffic_route_status",
		Description: "Read bounded state for a DIAG traffic-route observation run through the privileged broker.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in TrafficRouteRunInput) (*mcp.CallToolResult, TrafficRouteDocument, error) {
		runID := strings.TrimSpace(in.RunID)
		if runID == "" {
			return nil, nil, errors.New("run_id is required for traffic_route_status")
		}
		raw, err := brokerclient.Run(ctx, "diag-traffic",
			"status", "--run", runID, "--root", "/var/lib/diag/traffic-runs", "--json",
		)
		if err != nil {
			return nil, nil, err
		}
		var out TrafficRouteDocument
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, nil, fmt.Errorf("decode DIAG traffic status: %w", err)
		}
		return nil, out, nil
	})

	addTool(registry, &mcp.Tool{
		Name:        "traffic_route_report",
		Description: "Return the bounded structured DIAG report for a completed traffic-route observation run.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in TrafficRouteRunInput) (*mcp.CallToolResult, TrafficRouteDocument, error) {
		runID := strings.TrimSpace(in.RunID)
		if runID == "" {
			return nil, nil, errors.New("run_id is required for traffic_route_report")
		}
		raw, err := brokerclient.Run(ctx, "diag-traffic",
			"report", "--run", runID, "--root", "/var/lib/diag/traffic-runs", "--json",
		)
		if err != nil {
			return nil, nil, err
		}
		var out TrafficRouteDocument
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, nil, fmt.Errorf("decode DIAG traffic report: %w", err)
		}
		return nil, out, nil
	})

	addTool(registry, &mcp.Tool{
		Name:        "exec_classify",
		Description: "Classify a command as read_only, mutating, destructive or privileged and report whether current policy allows it. This is risk routing, not a sandbox.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ExecClassifyInput) (*mcp.CallToolResult, policy.CommandDecision, error) {
		var (
			decision policy.CommandDecision
			err      error
		)
		if strings.TrimSpace(in.Workdir) == "" {
			decision, err = manager.Policy().DecideCommand(in.Command, in.Args)
		} else {
			cwd, resolveErr := manager.Policy().CheckWorkdir(in.Workdir)
			if resolveErr != nil {
				return nil, decision, resolveErr
			}
			decision, err = manager.Policy().DecideCommandForWorkdir(in.Command, in.Args, cwd)
		}
		if err != nil && decision.Class == "" {
			return nil, decision, err
		}
		return nil, decision, nil
	})

	addTool(registry, &mcp.Tool{
		Name:        "approval_request",
		Description: "Create a pending one-time approval request for an exact destructive command, arguments, canonical workdir and trusted plan SHA-256. This never grants the approval.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ApprovalRequestInput) (*mcp.CallToolResult, approval.Request, error) {
		cwd, err := manager.Policy().CheckWorkdir(in.Workdir)
		if err != nil {
			return nil, approval.Request{}, err
		}
		decision, policyErr := manager.Policy().DecideCommandForWorkdir(in.Command, in.Args, cwd)
		if decision.Class != policy.ClassDestructive {
			return nil, approval.Request{}, fmt.Errorf("approval_request only accepts destructive operations, got %s", decision.Class)
		}
		if decision.Reason == "explicit denylist" {
			return nil, approval.Request{}, fmt.Errorf("explicitly denied command cannot be approved")
		}
		if decision.Profile != policy.ProfileOperator {
			return nil, approval.Request{}, fmt.Errorf("destructive approvals require operator profile")
		}
		if policyErr == nil {
			return nil, approval.Request{}, fmt.Errorf("destructive operation is already allowed and does not need approval")
		}
		if strings.TrimSpace(in.PlanHash) == "" {
			return nil, approval.Request{}, errors.New("plan_hash is required for approval_request")
		}
		ttl := time.Duration(in.TTLSeconds) * time.Second
		if in.TTLSeconds <= 0 {
			ttl = approval.DefaultTTL
		}
		out, err := approvalStore.RequestWithPlan(in.Command, in.Args, cwd, in.PlanHash, ttl)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "approval_status",
		Description: "Inspect a destructive approval request without exposing its secret token.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ApprovalStatusInput) (*mcp.CallToolResult, approval.Request, error) {
		out, err := approvalStore.Status(in.ApprovalID)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "approval_gate_status",
		Description: "Return the workflow-facing approval gate state. Pending waits for approval, expired becomes HOLD without mutation, granted becomes READY, and consumed becomes COMPLETED. Includes severity and a stable dedup key without exposing the approval secret.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ApprovalStatusInput) (*mcp.CallToolResult, approval.GateStatus, error) {
		out, err := approvalStore.Gate(in.ApprovalID)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_list",
		Description: "Return bounded structured status for all systemd services in the MCPshka read allowlist.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, systemdsvc.ListResult, error) {
		out, err := systemdServices.List(ctx)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_dependencies",
		Description: "Return a bounded dependency graph (Requires/Wants/After/Before) for an allowlisted systemd service.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceStatusInput) (*mcp.CallToolResult, systemdsvc.DependencyGraph, error) {
		out, err := systemdServices.Dependencies(ctx, in.Service)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_status",
		Description: "Return bounded structured state for an allowlisted systemd service. Status is read directly with fixed systemctl properties.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceStatusInput) (*mcp.CallToolResult, systemdsvc.Status, error) {
		out, err := systemdServices.Status(ctx, in.Service)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_logs",
		Description: "Return bounded recent journal lines for an allowlisted systemd service. Time, line count and bytes are hard-capped.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceLogsInput) (*mcp.CallToolResult, systemdsvc.Logs, error) {
		since := time.Duration(in.SinceSeconds) * time.Second
		out, err := systemdServices.Logs(ctx, in.Service, since, in.Lines, in.MaxBytes)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "journal_read",
		Description: "Read a bounded page from an allowlisted systemd journal. Initial reads use a capped lookback; follow-up reads use next_cursor.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JournalReadInput) (*mcp.CallToolResult, systemdsvc.JournalPage, error) {
		since := time.Duration(in.SinceSeconds) * time.Second
		out, err := systemdServices.JournalRead(ctx, in.Service, since, in.Lines, in.MaxBytes, in.Cursor)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_action",
		Description: "Start, stop or restart one explicitly mutation-allowlisted systemd service. MCPshka self-mutation remains reserved for guarded self-deploy. Requires idempotency and emits an audit event.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceActionInput) (*mcp.CallToolResult, systemdsvc.Status, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, systemdsvc.Status{}, errors.New("idempotency_key is required for service_action")
		}
		action := strings.ToLower(strings.TrimSpace(in.Action))
		payload := struct {
			Service string
			Action  string
		}{Service: in.Service, Action: action}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "service_action", payload, func() (systemdsvc.Status, error) {
			return systemdServices.Action(ctx, in.Service, action)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := action + "_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "service_action", Result: result,
				Details: map[string]any{"service": in.Service, "action": action},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_restart",
		Description: "Restart one explicitly restart-allowlisted systemd service and return its bounded status. MCPshka self-restart remains reserved for guarded self-deploy.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceRestartInput) (*mcp.CallToolResult, systemdsvc.Status, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, systemdsvc.Status{}, errors.New("idempotency_key is required for service_restart")
		}
		payload := struct {
			Service string
		}{Service: in.Service}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "service_restart", payload, func() (systemdsvc.Status, error) {
			return systemdServices.Restart(ctx, in.Service)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "restart_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "service_restart", Result: result,
				Details: map[string]any{"service": in.Service},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_list",
		Description: "List Docker containers with bounded entries and compact state fields.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerListInput) (*mcp.CallToolResult, dockerops.ListResult, error) {
		out, err := dockerService.List(ctx, in.MaxEntries)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_status",
		Description: "Return compact Docker state and health for one validated container name.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerContainerInput) (*mcp.CallToolResult, dockerops.Status, error) {
		out, err := dockerService.Status(ctx, in.Container)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_inspect",
		Description: "Return bounded container metadata including restart policy, Compose project/service labels, networks and mount destinations.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerContainerInput) (*mcp.CallToolResult, dockerops.Inspect, error) {
		out, err := dockerService.Inspect(ctx, in.Container)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_resources",
		Description: "Return one bounded no-stream Docker resource snapshot for a validated container.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerContainerInput) (*mcp.CallToolResult, dockerops.Resources, error) {
		out, err := dockerService.Resources(ctx, in.Container)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_logs",
		Description: "Return bounded recent Docker logs for one validated container name with hard time, line and byte caps.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerLogsInput) (*mcp.CallToolResult, dockerops.Logs, error) {
		since := time.Duration(in.SinceSeconds) * time.Second
		out, err := dockerService.Logs(ctx, in.Container, since, in.Lines, in.MaxBytes)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_action",
		Description: "Start, stop or restart one explicitly mutation-allowlisted Docker container. Mutations are serialized, destructive operations such as remove/kill are not exposed, and idempotency is required.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerActionInput) (*mcp.CallToolResult, dockerops.Status, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, dockerops.Status{}, errors.New("idempotency_key is required for docker_action")
		}
		action := strings.ToLower(strings.TrimSpace(in.Action))
		payload := struct {
			Container string
			Action    string
		}{Container: in.Container, Action: action}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "docker_action", payload, func() (dockerops.Status, error) {
			return dockerService.Action(ctx, in.Container, action)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := action + "_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "docker_action", Result: result,
				Details: map[string]any{"container": in.Container, "action": action},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_restart",
		Description: "Restart one explicitly restart-allowlisted Docker container and return compact state. Requires idempotency.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerRestartInput) (*mcp.CallToolResult, dockerops.Status, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, dockerops.Status{}, errors.New("idempotency_key is required for docker_restart")
		}
		payload := struct {
			Container string
		}{Container: in.Container}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "docker_restart", payload, func() (dockerops.Status, error) {
			return dockerService.Restart(ctx, in.Container)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "restart_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "docker_restart", Result: result,
				Details: map[string]any{"container": in.Container},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "idempotency_status",
		Description: "Inspect durable PENDING, COMPLETED or FAILED state for a retry key. PENDING after an interrupted request is UNKNOWN outcome and must be reconciled rather than blindly replayed.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in IdempotencyStatusInput) (*mcp.CallToolResult, idempotency.Status, error) {
		out, err := idempotencyStore.Lookup(in.Key)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "exec_start",
		Description: "Start one executable without shell interpretation after command-class policy checks. Optional idempotency_key makes transport retries return the original job instead of launching a duplicate. Compatibility: command=mcpshka with args beginning traffic-route is handled in-process through the bounded DIAG root-broker bridge so older cached MCP tool schemas remain usable without granting generic sudo.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ExecStartInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "candidate-image" {
			out, err := candidatePublishCompat(ctx, manager, leases, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "executor-fence" {
			out, e := executorFenceCompat(ctx, manager, in)
			return nil, out, e
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "executor-canary" {
			out, e := executorCanaryCompat(ctx, manager, in)
			return nil, out, e
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "health-snapshot" {
			out, e := healthSnapshotCompat(ctx, manager, healthCollector, in)
			return nil, out, e
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "release-prepare" {
			out, err := releasePrepareCompat(ctx, manager, idempotencyStore, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "admin-archive" {
			out, err := adminArchiveCompat(ctx, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "codex-session" {
			out, err := codexSessionCompat(ctx, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "artifact-upload" {
			out, err := artifactUploadCompat(ctx, manager, inbox, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "lease-review" {
			out, err := leaseReviewCompat(manager, leases, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "recovery-diagnose" {
			out, e := recoveryDiagnosisCompat(ctx, manager, leases, in)
			return nil, out, e
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "work-yield" {
			out, err := workYieldCompat(ctx, manager, leases, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "lease-heartbeat" {
			out, err := leaseHeartbeatCompat(manager, leases, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "project-context" {
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := projectContextCompat(manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "integration-worker" {
			out, err := integrationWorkerCompat(ctx, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "integration-recover" {
			out, err := integrationRecoveryCompat(ctx, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "integration" {
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := integrationCompat(ctx, integrations, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "pipeline" {
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := pipelineCompat(pipelines, manager, in)
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && (in.Args[0] == "project-task" || in.Args[0] == "lease-reconcile") {
			if len(in.Env) > 0 || in.ApprovalToken != "" || in.PlanHash != "" || strings.TrimSpace(in.IdempotencyKey) == "" {
				return nil, jobs.Snapshot{}, errors.New("managed recovery requires retry key and no overrides")
			}
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			var data any
			if in.Args[0] == "project-task" {
				if len(in.Args) != 3 {
					return nil, jobs.Snapshot{}, errors.New("project-task requires project path and workflow")
				}
				out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project-task", in.Args, func() (ProjectRunResult, error) {
					return startManagedWorkflow(manager, leases, deploys, profiles, ProjectRunInput{Path: in.Args[1], Workflow: in.Args[2], Managed: true, IdempotencyKey: in.IdempotencyKey})
				})
				if err != nil {
					return nil, jobs.Snapshot{}, err
				}
				return nil, out.Job, nil
			}
			if len(in.Args) != 2 {
				return nil, jobs.Snapshot{}, errors.New("lease-reconcile requires project path")
			}
			out, err := leases.RecoverManaged(in.Args[1], manager, deploys)
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			data = out
			raw, err := json.Marshal(data)
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			receipt, err := manager.StoreReceipt(in.Command, in.Args, in.Workdir, string(raw))
			return nil, receipt, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && (in.Args[0] == "knowledge" || in.Args[0] == "diag") {
			out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "knowledge-diag-compat", in.Args, func() (jobs.Snapshot, error) { return knowledgeDIAGCompat(ctx, manager, in) })
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && (in.Args[0] == "jobs-reconcile" || in.Args[0] == "jobs-audit") {
			if len(in.Env) > 0 || in.ApprovalToken != "" || in.PlanHash != "" || strings.TrimSpace(in.IdempotencyKey) == "" {
				return nil, jobs.Snapshot{}, errors.New("control-plane recovery does not accept overrides and requires retry key")
			}
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			if in.Args[0] == "jobs-reconcile" {
				if len(in.Args) != 2 {
					return nil, jobs.Snapshot{}, errors.New("jobs-reconcile requires one job id")
				}
				out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "jobs-reconcile", in.Args, func() (jobs.Snapshot, error) { return manager.Reconcile(in.Args[1]) })
				return nil, out, err
			}
			if len(in.Args) != 1 {
				return nil, jobs.Snapshot{}, errors.New("jobs-audit accepts no arguments")
			}
			data, err := json.Marshal(manager.RegistrySummary(64))
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := manager.StoreReceipt(in.Command, in.Args, in.Workdir, string(data))
			return nil, out, err
		}
		if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && in.Args[0] == "rootledger-reap" {
			if len(in.Args) != 3 || len(in.Env) > 0 || in.ApprovalToken != "" || in.PlanHash != "" || strings.TrimSpace(in.IdempotencyKey) == "" {
				return nil, jobs.Snapshot{}, errors.New("rootledger-reap requires operation, 16-hex identity and retry key; no environment or approval overrides")
			}
			if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
				return nil, jobs.Snapshot{}, err
			}
			if !brokerclient.Enabled() {
				return nil, jobs.Snapshot{}, errors.New("rootledger-reap requires PID-bound broker")
			}
			invoke := func() (string, error) {
				data, err := brokerclient.Run(ctx, "rootledger-reap", in.Args[1:]...)
				return string(data), err
			}
			var output string
			var err error
			if in.Args[1] == "status" {
				output, err = invoke()
			} else {
				output, err = runIdempotent(idempotencyStore, in.IdempotencyKey, "rootledger-reap", in.Args, invoke)
			}
			if err != nil {
				return nil, jobs.Snapshot{}, err
			}
			out, err := manager.StoreReceipt(in.Command, in.Args, in.Workdir, output)
			return nil, out, err
		}
		if plan, compat, parseErr := parseTrafficRouteCompat(in.Command, in.Args); compat {
			if parseErr != nil {
				return nil, jobs.Snapshot{}, parseErr
			}
			out, err := runTrafficRouteCompat(ctx, manager, idempotencyStore, in, plan)
			return nil, out, err
		}
		payload := struct {
			Command          string
			Args             []string
			Workdir          string
			TimeoutSeconds   int64
			OutputLimitBytes int64
			MemoryLimitBytes int64
			CPUTimeSeconds   int64
			ProcessLimit     int
			CPUQuotaPercent  int
			PlanHash         string
			Env              map[string]string
		}{in.Command, in.Args, in.Workdir, in.TimeoutSeconds, in.OutputLimitBytes, in.MemoryLimitBytes, in.CPUTimeSeconds, in.ProcessLimit, in.CPUQuotaPercent, in.PlanHash, in.Env}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "exec_start", payload, func() (jobs.Snapshot, error) {
			opts := jobs.StartOptions{
				OutputLimitBytes: in.OutputLimitBytes,
				MemoryLimitBytes: in.MemoryLimitBytes,
				ProcessLimit:     in.ProcessLimit,
				CPUQuotaPercent:  in.CPUQuotaPercent,
				ApprovalToken:    in.ApprovalToken,
				PlanHash:         in.PlanHash,
				Env:              in.Env,
			}
			// Match project_test: disk-backed test fixtures must retain the disk reserve.
			_, customTemp := in.Env["TMPDIR"]
			opts.PrivateTemp = filepath.Base(in.Command) == "go" && len(in.Args) > 0 && in.Args[0] == "test" && !customTemp
			if in.CPUTimeSeconds > 0 {
				opts.CPUTimeLimit = time.Duration(in.CPUTimeSeconds) * time.Second
			}
			if in.TimeoutSeconds > 0 {
				maxSeconds := int64(jobs.MaxJobTimeout / time.Second)
				if in.TimeoutSeconds > maxSeconds {
					opts.Timeout = jobs.MaxJobTimeout
				} else {
					opts.Timeout = time.Duration(in.TimeoutSeconds) * time.Second
				}
			}
			return manager.StartWithOptions(in.Command, in.Args, in.Workdir, opts)
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "job_status",
		Description: "Return state and exit information for a previously started job.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobIDInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		if e := authorizeScopedWorkReceipt(ctx, manager, in.JobID); e != nil {
			return nil, jobs.Snapshot{}, e
		}
		if e := authorizeUploadReceipt(ctx, manager, in.JobID); e != nil {
			return nil, jobs.Snapshot{}, e
		}
		out, err := manager.Get(in.JobID)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "job_output",
		Description: "Read bounded stdout or stderr bytes for a job. Continue from next_cursor; output is never dumped without a server-side cap.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobOutputInput) (*mcp.CallToolResult, jobs.Output, error) {
		if e := authorizeScopedWorkReceipt(ctx, manager, in.JobID); e != nil {
			return nil, jobs.Output{}, e
		}
		if e := authorizeUploadReceipt(ctx, manager, in.JobID); e != nil {
			return nil, jobs.Output{}, e
		}
		out, err := manager.Read(in.JobID, in.Stream, in.Cursor, in.Limit)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "job_cancel",
		Description: "Cancel a running job by signalling its entire process group; escalates from TERM to KILL after one second if necessary.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JobIDInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		out, err := manager.Cancel(in.JobID)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_list",
		Description: "List an allowed directory with bounded recursive depth and entry count. Symlinks are reported but never followed.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSListInput) (*mcp.CallToolResult, filesystem.ListResult, error) {
		out, err := files.List(in.Path, in.Depth, in.MaxEntries)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_read",
		Description: "Read a bounded byte range or tail of an allowed regular file. UTF-8 is returned as text; other bytes are base64. Small files include SHA-256 for safe edits.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSReadInput) (*mcp.CallToolResult, filesystem.ReadResult, error) {
		out, err := files.Read(in.Path, in.Cursor, in.Limit, in.Tail)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_find",
		Description: "Search file names or literal text under an allowed path. Results, file size and traversal are server-bounded; .git, node_modules and vendor are skipped.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSFindInput) (*mcp.CallToolResult, filesystem.FindResult, error) {
		out, err := files.Find(in.Path, in.Pattern, in.Mode, in.MaxResults)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_patch",
		Description: "Atomically replace exact UTF-8 text in an allowed file. Requires the SHA-256 observed by fs_read and an exact replacement count to reject stale or ambiguous writes.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSPatchInput) (*mcp.CallToolResult, filesystem.PatchResult, error) {
		// Bind retry identity to the holder secret without recording the secret
		// itself in durable idempotency metadata, logs or audit.
		holderDigest := sha256.Sum256([]byte(in.LeaseToken))
		payload := struct {
			Path                 string
			OldText              string
			NewText              string
			ExpectedSHA256       string
			ExpectedReplacements int
			LeaseTokenSHA256     string
		}{in.Path, in.OldText, in.NewText, in.ExpectedSHA256, in.ExpectedReplacements, hex.EncodeToString(holderDigest[:])}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "fs_patch", payload, func() (filesystem.PatchResult, error) {
			var out filesystem.PatchResult
			err := manager.WithIdleProject(filepath.Dir(in.Path), func() error {
				apply := func() error {
					var e error
					out, e = files.Patch(in.Path, in.OldText, in.NewText, in.ExpectedSHA256, in.ExpectedReplacements)
					return e
				}
				if in.LeaseToken == "" {
					if e := guard(filepath.Dir(in.Path), ""); e != nil {
						return e
					}
					return apply()
				}
				// A holder token does not override workflow/deployment fencing.
				if e := pipelines.Guard(filepath.Dir(in.Path), ""); e != nil {
					return e
				}
				return leases.WithInteractiveHolder(filepath.Dir(in.Path), in.LeaseToken, apply)
			})
			return out, err
		})
		return nil, out, err
	})

	// Housekeeping starts with evidence only: no filenames or ages authorize deletion.
	makeHostInventory := func(ctx context.Context, path string) (systeminfo.HostStorageInventory, error) {
		result, err := systeminfo.InventoryHostStorage(ctx, manager.Policy(), path)
		if err != nil {
			return result, err
		}
		if status, e := git.Status(path, 8192); e == nil {
			if status.Truncated {
				result.Git = "unknown: Git status truncated"
			} else if status.Dirty {
				result.Git = "known: uncommitted changes"
			} else {
				result.Git = "known: clean"
			}
		}
		if lease, e := leases.Status(path); e == nil {
			if lease.Held {
				result.Leases = "known: writer lease active"
			} else if lease.ReconciliationRequired {
				result.Leases = "unknown: owner reconciliation required"
			} else {
				result.Leases = "known: no writer lease"
			}
		}
		activity := manager.ProjectActivity(path, 64)
		if activity.Truncated || activity.UnknownCount > 0 {
			result.ActiveJobs = fmt.Sprintf("unknown: %d active/uncertain jobs, %d unknown, truncated=%t", activity.Count, activity.UnknownCount, activity.Truncated)
		} else {
			result.ActiveJobs = fmt.Sprintf("known: %d tracked active jobs", activity.Count)
		}
		return result, nil
	}
	addTool(registry, &mcp.Tool{
		Name:        "host_storage_inventory",
		Description: "Inspect storage purposes, bounded sizes and Git/writer evidence. Inaccessible production, mounts, processes and jobs are explicitly UNKNOWN; never interpreted as disposable.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostStorageInventoryInput) (*mcp.CallToolResult, systeminfo.HostStorageInventory, error) {
		out, err := makeHostInventory(ctx, in.Path)
		return nil, out, err
	})
	addTool(registry, &mcp.Tool{
		Name:        "host_housekeeping_plan",
		Description: "Conservative KEEP/REVIEW storage plan with exact zero verified reclaim until process, Docker mounts, jobs, leases and pinned production/rollback evidence are available. Never deletes files.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostStorageInventoryInput) (*mcp.CallToolResult, systeminfo.HostHousekeepingPlan, error) {
		inventory, err := makeHostInventory(ctx, in.Path)
		if err != nil {
			return nil, systeminfo.HostHousekeepingPlan{}, err
		}
		return nil, systeminfo.PlanHostHousekeeping(inventory), nil
	})

	addTool(registry, &mcp.Tool{
		Name:        "host_relocate_plan",
		Description: "Read-only evidence and dependency review for a proposed filesystem relocation. Returns HOLD until fixed source identity, systemd, Docker, Git worktrees, Python environments, jobs and rollback are all verified. Does not move data.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostRelocatePlanInput) (*mcp.CallToolResult, systeminfo.HostRelocatePlan, error) {
		out, err := systeminfo.PlanHostRelocate(ctx, manager.Policy(), in.Source, in.Destination)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_stat",
		Description: "Inspect file, directory or symlink metadata without following the final symlink; a missing entry is reported explicitly.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSStatInput) (*mcp.CallToolResult, filesystem.Entry, error) {
		out, err := files.StatPath(in.Path)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "fs_write",
		Description: "Create or SHA-pinned atomic replacement of a regular file within allowed roots. Accepts base64 data up to 64 KiB; refuses symlink destination or stale file. No delete or chmod.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in FSWriteInput) (*mcp.CallToolResult, filesystem.AtomicWriteResult, error) {
		payload := struct{ Path, ContentBase64, ExpectedSHA256 string }{in.Path, in.ContentBase64, in.ExpectedSHA256}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "fs_write", payload, func() (filesystem.AtomicWriteResult, error) {
			var result filesystem.AtomicWriteResult
			err := manager.WithIdleProject(filepath.Dir(in.Path), func() error {
				if err := guard(filepath.Dir(in.Path), ""); err != nil {
					return err
				}
				var writeErr error
				result, writeErr = files.AtomicWrite(in.Path, in.ContentBase64, in.ExpectedSHA256)
				return writeErr
			})
			return result, err
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "git_status",
		Description: "Return bounded structured Git status for a repository under an allowed root, without invoking a shell.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in GitStatusInput) (*mcp.CallToolResult, gitops.StatusResult, error) {
		out, err := git.Status(in.Path, in.Limit)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "git_diff",
		Description: "Return a bounded working-tree or staged Git diff. External diff drivers and textconv are disabled.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in GitDiffInput) (*mcp.CallToolResult, gitops.DiffResult, error) {
		out, err := git.Diff(in.Path, in.Cached, in.ContextLines, in.Limit)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_detect",
		Description: "Identify a project root, Git state and common language/build markers without executing project code.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectDetectInput) (*mcp.CallToolResult, project.Result, error) {
		out, err := projects.Detect(in.Path)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_profile",
		Description: "Resolve a reusable bounded workflow profile for a project. Repository-local .mcpshka/profile.json overrides built-in profiles after strict validation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectProfileInput) (*mcp.CallToolResult, projectprofile.Resolution, error) {
		out, err := profiles.Resolve(in.Path)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "workflow_checkpoint_start",
		Description: "Create a durable P7 workflow checkpoint from a policy-resolved named project profile plan, pinned by SHA-256. Duplicate starts with the same workflow identity and plan are safe; a changed plan is rejected. This does not execute any step.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in WorkflowCheckpointStartInput) (*mcp.CallToolResult, projectprofile.Checkpoint, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, projectprofile.Checkpoint{}, errors.New("idempotency_key required")
		}
		payload := struct{ WorkflowID, Path, Workflow string }{in.WorkflowID, in.Path, in.Workflow}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "workflow_checkpoint_start", payload, func() (projectprofile.Checkpoint, error) {
			db := manager.Database()
			if db == nil {
				return projectprofile.Checkpoint{}, errors.New("durable SQLite authority unavailable")
			}
			plan, err := profiles.Plan(in.Path, in.Workflow)
			if err != nil {
				return projectprofile.Checkpoint{}, err
			}
			checkpoint, _, err := projectprofile.StartCheckpoint(db, in.WorkflowID, plan.Fingerprint)
			return checkpoint, err
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "workflow_checkpoint_status",
		Description: "Read one durable P7 workflow step checkpoint from the SQLite authority. A missing or invalid checkpoint fails closed; this read-only tool never claims or replays a step.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in WorkflowCheckpointInput) (*mcp.CallToolResult, projectprofile.Checkpoint, error) {
		db := manager.Database()
		if db == nil {
			return nil, projectprofile.Checkpoint{}, errors.New("durable SQLite authority unavailable")
		}
		out, err := projectprofile.LoadCheckpoint(db, in.WorkflowID)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_run",
		Description: "Run one named workflow from the resolved reusable project profile as a normal bounded MCPshka job. Request limits may only tighten, never raise, profile limits.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectRunInput) (*mcp.CallToolResult, ProjectRunResult, error) {
		payload := struct {
			Path             string
			Workflow         string
			TimeoutSeconds   int64
			OutputLimitBytes int64
			Managed          bool
		}{in.Path, in.Workflow, in.TimeoutSeconds, in.OutputLimitBytes, in.Managed}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project_run", payload, func() (ProjectRunResult, error) {
			if in.Managed {
				return startManagedWorkflow(manager, leases, deploys, profiles, in)
			}
			plan, err := profiles.Plan(in.Path, in.Workflow)
			if err != nil {
				return ProjectRunResult{}, err
			}
			opts := profileJobOptions(plan, in.TimeoutSeconds, in.OutputLimitBytes)
			job, err := manager.StartWithOptions(plan.Command, plan.Args, plan.Root, opts)
			return ProjectRunResult{Plan: plan, Job: job}, err
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "started"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "project_run", Workdir: in.Path, Result: result,
				Details: map[string]any{"workflow": in.Workflow, "profile": out.Plan.Profile},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_lease_acquire",
		Description: "Atomically acquire the single-writer lease for a project's canonical Git root. Returns a secret token required for release.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectLeaseAcquireInput) (*mcp.CallToolResult, projectlease.AcquireResult, error) {
		payload := struct {
			Path  string
			Owner string
		}{in.Path, in.Owner}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project_lease_acquire", payload, func() (projectlease.AcquireResult, error) {
			var out projectlease.AcquireResult
			err := manager.WithIdleProject(in.Path, func() error {
				if err := pipelines.Guard(in.Path, ""); err != nil {
					return err
				}
				sum := sha256.Sum256([]byte(in.IdempotencyKey))
				var err error
				out, err = leases.AcquireTracked(in.Path, in.Owner, hex.EncodeToString(sum[:16]))
				return err
			})
			return out, err
		})
		if err == nil {
			current, checkErr := leases.ValidateHolder(in.Path, out.Token)
			if checkErr != nil {
				return nil, projectlease.AcquireResult{}, checkErr
			}
			out.Status = current
		}
		if logger := manager.AuditLogger(); logger != nil {
			result := "acquired"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{Type: "project_lease_acquire", Workdir: in.Path, Result: result, Details: map[string]any{"owner": in.Owner}})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_lease_status",
		Description: "Inspect the single-writer lease for a project's canonical Git root without exposing the secret release token.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectLeaseStatusInput) (*mcp.CallToolResult, ProjectLeaseRecoveryStatus, error) {
		out, err := leases.Status(in.Path)
		if err != nil {
			return nil, ProjectLeaseRecoveryStatus{}, err
		}
		claim, claimErr := pipelines.ProjectClaim(out.ProjectRoot)
		if manager.Database() == nil {
			claimErr = errors.New("SQLite authority unavailable")
		}
		return nil, leaseSchedulingStatus(out, manager.ProjectActivity(out.ProjectRoot, 16), claim, claimErr), nil
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_lease_admin_review",
		Description: "Inspect administrative takeover prerequisites without changing writer ownership. A review is not an authorization or a transfer receipt.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectLeaseStatusInput) (*mcp.CallToolResult, projectlease.AdministrativeReview, error) {
		out, err := leases.ReviewAdministrativeTransfer(in.Path)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_lease_heartbeat",
		Description: "Renew a tracked SQLite project lease with its holder token. Legacy leases cannot be auto-recovered. Use a NEW retry key per heartbeat.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectLeaseHeartbeatInput) (*mcp.CallToolResult, projectlease.Status, error) {
		payload := struct{ Path, Token string }{in.Path, in.Token}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project_lease_heartbeat", payload, func() (projectlease.Status, error) {
			return leases.HeartbeatRefresh(in.Path, in.Token)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "heartbeat_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{Type: "project_lease_heartbeat", Workdir: in.Path, Result: result})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_lease_release",
		Description: "Release a project's single-writer lease only when the caller presents the current secret lease token.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectLeaseReleaseInput) (*mcp.CallToolResult, projectlease.ReleaseResult, error) {
		payload := struct {
			Path  string
			Token string
		}{in.Path, in.Token}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project_lease_release", payload, func() (projectlease.ReleaseResult, error) {
			return leases.Release(in.Path, in.Token)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "released"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{Type: "project_lease_release", Workdir: in.Path, Result: result})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_test",
		Description: "Choose a bounded test strategy from project markers and start it as a normal MCPshka job without shell interpretation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectTestInput) (*mcp.CallToolResult, ProjectTestResult, error) {
		payload := struct {
			Path             string
			TimeoutSeconds   int64
			OutputLimitBytes int64
		}{in.Path, in.TimeoutSeconds, in.OutputLimitBytes}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project_test", payload, func() (ProjectTestResult, error) {
			plan, err := projects.PlanTest(in.Path)
			if err != nil {
				return ProjectTestResult{}, err
			}
			opts := projectJobOptions(in.TimeoutSeconds, in.OutputLimitBytes)
			if plan.Kind == "go" {
				opts.PrivateTemp = true
				// Linking large test binaries alongside the go command peaks just
				// over 1 GiB on H96; a full suite also needs more than 30m CPU.
				opts.Env = map[string]string{"GOMAXPROCS": "2", "GOMEMLIMIT": "640MiB"}
				opts.MemoryLimitBytes = goTestMemoryLimit
				opts.CPUTimeLimit = goTestCPUTimeLimit
			}
			job, err := manager.StartWithOptions(plan.Command, plan.Args, plan.Root, opts)
			return ProjectTestResult{Plan: plan, Job: job}, err
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_build",
		Description: "Choose a safe marker-based build strategy and start it as a bounded MCPshka job without shell interpretation.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectBuildInput) (*mcp.CallToolResult, ProjectBuildResult, error) {
		payload := struct {
			Path             string
			TimeoutSeconds   int64
			OutputLimitBytes int64
		}{in.Path, in.TimeoutSeconds, in.OutputLimitBytes}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project_build", payload, func() (ProjectBuildResult, error) {
			plan, err := projects.PlanBuild(in.Path)
			if err != nil {
				return ProjectBuildResult{}, err
			}
			opts := projectJobOptions(in.TimeoutSeconds, in.OutputLimitBytes)
			job, err := manager.StartWithOptions(plan.Command, plan.Args, plan.Root, opts)
			return ProjectBuildResult{Plan: plan, Job: job}, err
		})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_verify",
		Description: "Verify the deployed MCPshka project against an expected production version. Checks Git cleanliness, installed and rollback binaries, MCPshka and tunnel services, health/ready endpoints, DNS, and outbound HTTPS with bounded results.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectVerifyInput) (*mcp.CallToolResult, verify.Result, error) {
		out, err := verifier.Verify(ctx, in.Path, in.ExpectedVersion)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_deploy",
		Description: "Schedule a guarded MCPshka self-deployment from an authenticated operator chat workflow. Signed admission requires the SHA-named candidate plus .release-plan.json and .ci-receipt.json companions prepared after independent CI verification; see docs/RELEASE_PROMOTION.md. The detached fixed root helper preserves rollback, verifies exact hashes and health/tunnel/DNS/HTTPS, and rolls back on failure. idempotency_key is required.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectDeployInput) (*mcp.CallToolResult, deploy.Result, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, deploy.Result{}, errors.New("idempotency_key is required for project_deploy")
		}
		payload := struct {
			Path            string
			CandidatePath   string
			ExpectedVersion string
		}{in.Path, in.CandidatePath, in.ExpectedVersion}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, reservedDeployOperation, payload, func() (deploy.Result, error) {
			receipt, err := idempotencyStore.Lookup(in.IdempotencyKey)
			if err != nil {
				return deploy.Result{}, err
			}
			id, err := reservedDeploymentID(in.IdempotencyKey, receipt)
			if err != nil {
				return deploy.Result{}, err
			}
			return deploys.StartReserved(ctx, in.Path, in.CandidatePath, in.ExpectedVersion, id)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "accepted"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "project_deploy", Workdir: in.Path, Result: result,
				Details: map[string]any{
					"deployment_id":  out.DeploymentID,
					"target_version": in.ExpectedVersion,
				},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "broker_install",
		Description: "Schedule the pinned MCPshka privileged-broker installer through a detached transient unit. No arbitrary privileged command or arguments are exposed. idempotency_key is required.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in BrokerInstallInput) (*mcp.CallToolResult, deploy.BrokerInstallResult, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, deploy.BrokerInstallResult{}, errors.New("idempotency_key is required for broker_install")
		}
		payload := struct {
			Path string
		}{Path: in.Path}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "broker_install", payload, func() (deploy.BrokerInstallResult, error) {
			return deploys.InstallBroker(ctx, in.Path)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "accepted"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "broker_install", Workdir: in.Path, Result: result,
				Details: map[string]any{"operation_id": out.OperationID, "unit": out.Unit},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_user_migrate",
		Description: "Schedule the pinned MCPshka root-to-service-user migration through a detached guarded transient unit. The helper verifies broker/auth/control-path prerequisites and rolls the service unit back on failed health verification. idempotency_key is required.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceUserMigrateInput) (*mcp.CallToolResult, deploy.ServiceUserMigrationResult, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, deploy.ServiceUserMigrationResult{}, errors.New("idempotency_key is required for service_user_migrate")
		}
		payload := struct {
			Path string
		}{Path: in.Path}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "service_user_migrate", payload, func() (deploy.ServiceUserMigrationResult, error) {
			return deploys.MigrateServiceUser(ctx, in.Path)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "accepted"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "service_user_migrate", Workdir: in.Path, Result: result,
				Details: map[string]any{"operation_id": out.OperationID, "unit": out.Unit, "status_path": out.StatusPath},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_deploy_reconcile",
		Description: "Read bounded durable deployment evidence, correlation IDs and stale/UNKNOWN blockers after restart or lost replies. Never rewrites terminal state, retries, deploys or grants authority. Pending remains HOLD until independently reconciled.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, deploy.Reconciliation, error) {
		out, err := deploys.Reconcile()
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_deploy_status",
		Description: "Read the durable bounded status of a deployment previously scheduled by project_deploy.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectDeployStatusInput) (*mcp.CallToolResult, deploy.Status, error) {
		out, err := deploys.Status(in.DeploymentID)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "project_cleanup_candidates",
		Description: "Snapshot bounded candidate content and actual production/rollback identities. UNKNOWN ownership or writer exclusion returns HOLD; filename/state-directory prefixes never authorize deletion. Apply requires the exact fingerprint and idempotency.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectCandidateCleanupInput) (*mcp.CallToolResult, deploy.CandidateCleanup, error) {
		leaseView, err := leases.Status(in.Path)
		if err != nil {
			return nil, deploy.CandidateCleanup{}, err
		}
		in.Path = leaseView.ProjectRoot
		cleanup := func(fingerprint string) (deploy.CandidateCleanup, error) {
			if in.CandidateID != "" {
				return deploys.CleanupOwnedCandidate(ctx, in.Path, in.CandidateID, fingerprint)
			}
			return deploys.CleanupCandidates(ctx, in.Path, fingerprint)
		}
		if strings.TrimSpace(in.ExpectedFingerprint) == "" {
			out, err := cleanup("")
			return nil, out, err
		}
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, deploy.CandidateCleanup{}, errors.New("idempotency_key is required when applying project_cleanup_candidates")
		}
		payload := struct {
			Path        string
			Fingerprint string
			CandidateID string
		}{in.Path, in.ExpectedFingerprint, in.CandidateID}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "project_cleanup_candidates", payload, func() (deploy.CandidateCleanup, error) {
			var out deploy.CandidateCleanup
			err := candidateCleanupAdmission(manager, leases, in.Path, func() error { var e error; out, e = cleanup(in.ExpectedFingerprint); return e })
			return out, err
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "applied"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "project_cleanup_candidates", Workdir: in.Path, Result: result,
				Details: map[string]any{"removed": len(out.Remove), "removed_bytes": out.RemoveBytes},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "artifact_get",
		Description: "Create a short-lived download ticket for an allowed regular file. The file bytes are not returned through MCP context. Use download_path on the authenticated HTTP transport.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ArtifactGetInput) (*mcp.CallToolResult, artifacts.Ticket, error) {
		out, err := artifactManager.Create(in.Path)
		return nil, out, err
	})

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

	// Optional Face ID portal has a separate socket: never expose the MCP API
	// through Tailscale Serve. A missing origin disables the listener entirely.
	portalListener, err := openPasskeyListener()
	if err != nil {
		return fmt.Errorf("passkey listener setup: %w", err)
	}
	var portalServer *http.Server
	var portalErrors chan error
	if portalListener != nil {
		portalServer = &http.Server{Handler: passkeyOnlyHandler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 30 * time.Second}
		portalErrors = make(chan error, 1)
		go func() { portalErrors <- portalServer.Serve(portalListener) }()
		defer portalServer.Close()
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           httpHandlerWithCoordinator(manager, files, authenticator, artifacts.New(manager.Policy(), artifacts.DefaultTTL, artifacts.DefaultMaxActive), coordinator),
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
	return mux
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
	// DIAG `make test` runs only through the sealed root Workbench recipe.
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
	stop := func() {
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
