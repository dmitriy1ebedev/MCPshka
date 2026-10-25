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
	"mcpshka/internal/protectedcore"
	"mcpshka/internal/selfheal"
	"mcpshka/internal/systemdsvc"
	"mcpshka/internal/verify"
	"mcpshka/internal/workbenchruntime"
)

const Version = "0.1.193"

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
	LeaseToken       string            "json:\"lease_token,omitempty\" jsonschema:\"Optional current interactive lease token: the holder may run jobs in its own leased project.\""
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
	LeaseToken     string `json:"lease_token,omitempty" jsonschema:"Optional current tracked interactive lease token; only the exact holder may write under an active lease."`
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

type ProjectOnboardPreview struct {
	Current       *projectprofile.Resolution `json:"current,omitempty"`
	Proposed      *projectprofile.Profile    `json:"proposed,omitempty"`
	ProposalError string                     `json:"proposal_error,omitempty"`
}

type ProjectOnboardInput struct {
	Path           string                  `json:"path" jsonschema:"Repository path under /root/repos."`
	Profile        *projectprofile.Profile `json:"profile,omitempty" jsonschema:"Reviewed profile (schema, name, workflows with command/args/timeout_seconds/output_limit_bytes). Omit to register the drafted proposal."`
	IdempotencyKey string                  `json:"idempotency_key" jsonschema:"Required retry key."`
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
	Packages         []string `json:"packages,omitempty" jsonschema:"Optional module-relative Go packages, for example ./internal/jobs."`
	Run              string   `json:"run,omitempty" jsonschema:"Optional Go test name regular expression."`
	Path             string   "json:\"path\" jsonschema:\"Project path inside an allowed filesystem root.\""
	TimeoutSeconds   int64    "json:\"timeout_seconds,omitempty\" jsonschema:\"Wall-clock timeout in seconds; defaults to 1800 and is capped at 21600.\""
	OutputLimitBytes int64    "json:\"output_limit_bytes,omitempty\" jsonschema:\"Combined stdout+stderr bytes stored on disk; defaults to 33554432 and is capped at 67108864.\""
	LeaseToken       string   "json:\"lease_token,omitempty\" jsonschema:\"Optional current interactive lease token: the holder may test its own leased project.\""
	IdempotencyKey   string   "json:\"idempotency_key\" jsonschema:\"Required retry key. Reusing it returns the original test job.\""
}

type ProjectTestResult struct {
	Plan project.TestPlan "json:\"plan\""
	Job  jobs.Snapshot    "json:\"job\""
}

type ProjectBuildInput struct {
	Path             string "json:\"path\" jsonschema:\"Project path inside an allowed filesystem root.\""
	TimeoutSeconds   int64  "json:\"timeout_seconds,omitempty\" jsonschema:\"Wall-clock timeout in seconds; defaults to 1800 and is capped at 21600.\""
	OutputLimitBytes int64  "json:\"output_limit_bytes,omitempty\" jsonschema:\"Combined stdout+stderr bytes stored on disk; defaults to 33554432 and is capped at 67108864.\""
	LeaseToken       string "json:\"lease_token,omitempty\" jsonschema:\"Optional current interactive lease token: the holder may build its own leased project.\""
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
	if tool.OutputSchema == nil {
		// Default inference maps json.RawMessage to a byte array, so outputs
		// carrying raw JSON (job external bindings) failed validation.
		if s, err := jsonschema.For[Out](&jsonschema.ForOptions{TypeSchemas: rawJSONSchemas}); err == nil && s.Type == "object" {
			tool.OutputSchema = s
		}
	}
	wrapped := func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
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
		// Runs before the admission gate: the target tool enters it itself.
		if isToolInvokeCompat(tool.Name, input) {
			snapshot, err := r.toolInvokeCompat(ctx, input)
			if err != nil {
				return nil, zero, err
			}
			out, _ := any(snapshot).(Out)
			return nil, out, nil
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
		if tool.Name == "cloud_agent_task" || tool.Name == "cloud_agent_poll" || strings.HasPrefix(tool.Name, "admin_session_") || strings.HasPrefix(tool.Name, "admin_archive_") || strings.HasPrefix(tool.Name, "codex_session_") || isArchiveCompat(tool.Name, input) || isCodexSessionCompat(tool.Name, input) {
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
		replayPending := false
		if !begin.Fresh {
			var receipt contractReceipt[Out]
			state, err := r.store.ReadResult(ledgerKey, operation, fingerprint, &receipt)
			if err != nil {
				return nil, zero, err
			}
			replayPending = state == idempotency.Pending && c.ReplayPending
			if state != idempotency.Completed && !replayPending {
				return nil, zero, errors.New("contract outcome UNKNOWN; use mutation_probe; do not retry with a new key")
			}
		}
		if !begin.Fresh && !replayPending {
			var receipt contractReceipt[Out]
			if _, err := r.store.ReadResult(ledgerKey, operation, fingerprint, &receipt); err != nil {
				return nil, zero, err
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
	}
	wrapped = classifyHandler(wrapped)
	if r.invokers == nil {
		r.invokers = map[string]toolInvoker{}
	}
	r.invokers[tool.Name] = invokerFor(wrapped)
	mcp.AddTool(r.server, tool, wrapped)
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
