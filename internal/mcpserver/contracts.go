package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/approval"
	"mcpshka/internal/audit"
	"mcpshka/internal/healthlayer"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/readiness"
)

type mutationContract struct {
	Probe        string `json:"probe"`
	Recovery     string `json:"recovery"`
	Key          string `json:"key"`
	OutputLimit  int    `json:"output_limit_bytes"`
	BeforeAfter  bool   `json:"before_after"`
	Irreversible bool   `json:"irreversible,omitempty"`
	// ReplayPending lets the same retry key re-run a handler whose backend
	// replays its own journaled outcome, so a lost response is not UNKNOWN.
	ReplayPending bool `json:"replay_pending,omitempty"`
}

func (c mutationContract) validate() error {
	if c.Probe == "" || c.Recovery == "" || c.Key == "" || c.OutputLimit < 1 || c.OutputLimit > 131072 || !c.BeforeAfter {
		return errors.New("mutation contract requires probe, retry key, recovery, bounded output and before/after")
	}
	if c.Irreversible && c.Recovery != "APPROVAL_REQUIRED" {
		return errors.New("irreversible mutation requires approval")
	}
	return nil
}
func contract(probe, recovery, key string) mutationContract {
	return mutationContract{Probe: probe, Recovery: recovery, Key: key, OutputLimit: 131072, BeforeAfter: true, Irreversible: recovery == "APPROVAL_REQUIRED"}
}

func replayable(c mutationContract) mutationContract {
	c.ReplayPending = true
	return c
}

var mutationContracts = map[string]mutationContract{
	"cloud_agent_task":                  contract("state_status", "cloud_task_status", "idempotency_key"),
	"cloud_agent_poll":                  contract("cloud_task_status", "cloud_task_status", "idempotency_key"),
	"docker_smoke":                      replayable(contract("docker_smoke_status", "docker_smoke_status", "idempotency_key")),
	"project_create":                    contract("state_status", "APPROVAL_REQUIRED", "idempotency_key"),
	"media_stream":                      contract("state_status", "media_stream", "idempotency_key"),
	"webos_deploy":                      replayable(contract("state_status", "approved_task_status", "idempotency_key")),
	"approved_task_prepare":             replayable(contract("approved_task_status", "approved_task_status", "idempotency_key")),
	"approved_task_execute":             contract("approved_task_status", "APPROVAL_REQUIRED", "idempotency_key"),
	"storage_connect":                   contract("storage_auth_status", "storage_auth_status", "idempotency_key"),
	"storage_oauth_app_set":             contract("storage_providers", "storage_providers", "idempotency_key"),
	"storage_auth_accept":               contract("storage_auth_status", "storage_auth_status", "idempotency_key"),
	"storage_mkdir":                     replayable(contract("storage_transfer_status", "storage_transfer_status", "idempotency_key")),
	"storage_upload":                    replayable(contract("storage_transfer_status", "storage_transfer_status", "idempotency_key")),
	"storage_download":                  replayable(contract("storage_transfer_status", "storage_transfer_status", "idempotency_key")),
	"storage_move":                      replayable(contract("storage_transfer_status", "storage_transfer_status", "idempotency_key")),
	"storage_rename":                    replayable(contract("storage_transfer_status", "storage_transfer_status", "idempotency_key")),
	"storage_trash":                     replayable(contract("storage_transfer_status", "storage_transfer_status", "idempotency_key")),
	"backup_create":                     replayable(contract("backup_status", "backup_status", "idempotency_key")),
	"backup_verify":                     replayable(contract("backup_status", "backup_status", "idempotency_key")),
	"knowledge_import_chat":             contract("knowledge_health", "knowledge_health", "idempotency_key"),
	"project_lease_admin_fence_repair":  contract("project_lease_admin_fence_preview", "project_lease_admin_fence_preview", "idempotency_key"),
	"release_build_prepare":             contract("state_status", "state_status", "idempotency_key"),
	"release_prepare":                   contract("job_status", "job_cancel", "idempotency_key"),
	"release_local":                     contract("state_status", "state_status", "idempotency_key"),
	"forge_ci":                          contract("job_status", "job_cancel", "idempotency_key"),
	"integration_worker_launch":         contract("integration_approval_status", "integration_worker_status", "idempotency_key"),
	"integration_worker_fence":          contract("integration_worker_status", "integration_worker_status", "idempotency_key"),
	"integration_worker_recover":        contract("integration_worker_status", "integration_worker_status", "idempotency_key"),
	"integration_worker_abort":          contract("integration_recovery_status", "integration_recovery_status", "idempotency_key"),
	"executor_admin_stale_reconcile":    replayable(contract("executor_admin_stale_preview", "executor_admin_stale_preview", "idempotency_key")),
	"executor_fence":                    contract("executor_fence_status", "executor_fence_status", "idempotency_key"),
	"integration_enqueue":               contract("integration_status", "integration_status", "idempotency_key"),
	"integration_cancel":                contract("integration_status", "integration_status", "idempotency_key"),
	"integration_recover":               contract("integration_recovery_status", "integration_recovery_status", "idempotency_key"),
	"integration_test_prepare":          contract("state_status", "state_status", "idempotency_key"),
	"integration_approve":               contract("integration_status", "integration_status", "idempotency_key"),
	"integration_publish_main":          contract("integration_recovery_status", "integration_recovery_status", "idempotency_key"),
	"project_work_yield":                contract("project_lease_status", "project_work_yield_status", "idempotency_key"),
	"artifact_upload_begin":             contract("artifact_upload_status", "artifact_upload_cancel", "idempotency_key"),
	"artifact_upload_chunk":             contract("artifact_upload_status", "artifact_upload_status", "idempotency_key"),
	"artifact_upload_finish":            contract("artifact_upload_status", "artifact_upload_status", "idempotency_key"),
	"artifact_upload_cancel":            contract("artifact_upload_status", "artifact_upload_status", "idempotency_key"),
	"knowledge_write":                   contract("knowledge_health", "knowledge_health", "idempotency_key"),
	"search_reindex":                    contract("index_health", "index_health", "idempotency_key"),
	"diag_investigation_start":          contract("diag_investigation_status", "diag_investigation_cancel", "idempotency_key"),
	"diag_investigation_cancel":         contract("diag_investigation_status", "diag_investigation_status", "idempotency_key"),
	"workflow_start":                    contract("workflow_status", "workflow_resume", "idempotency_key"),
	"workflow_resume":                   contract("workflow_status", "workflow_resume", "idempotency_key"),
	"rescue_start":                      contract("rescue_status", "rescue_start", "idempotency_key"),
	"network_stage_apply":               contract("network_stage_status", "network_stage_rollback", "idempotency_key"),
	"network_stage_commit":              contract("network_stage_status", "network_stage_rollback", "idempotency_key"),
	"network_stage_rollback":            contract("network_stage_status", "network_stage_rollback", "idempotency_key"),
	"traffic_route_start":               contract("traffic_route_status", "bounded_expiry", "idempotency_key"),
	"approval_request":                  contract("approval_status", "bounded_expiry", "idempotency_key"),
	"service_action":                    contract("service_status", "service_action", "idempotency_key"),
	"service_restart":                   contract("service_status", "service_action", "idempotency_key"),
	"docker_action":                     contract("docker_status", "docker_action", "idempotency_key"),
	"docker_restart":                    contract("docker_status", "docker_action", "idempotency_key"),
	"exec_start":                        contract("job_status", "job_cancel", "idempotency_key"),
	"job_cancel":                        contract("job_status", "job_cancel", "job_id"),
	"fs_patch":                          contract("fs_read", "fs_patch", "idempotency_key"),
	"fs_write":                          contract("fs_stat", "fs_write", "idempotency_key"),
	"root_task_begin_passkey":           contract("root_task_status", "bounded_expiry", "idempotency_key"),
	"root_task_authorize":               contract("root_task_status", "bounded_expiry", "idempotency_key"),
	"root_task_execute":                 contract("root_task_status", "bounded_expiry", "idempotency_key"),
	"admin_session_begin":               contract("admin_session_status", "admin_session_end", "idempotency_key"),
	"admin_session_end":                 contract("admin_session_status", "admin_session_end", "idempotency_key"),
	"admin_session_authorize_task":      contract("root_task_status", "admin_session_end", "idempotency_key"),
	"admin_session_retire_deployment":   contract("project_deploy_status", "admin_session_end", "idempotency_key"),
	"admin_archive_prepare":             contract("admin_archive_status", "admin_archive_status", "idempotency_key"),
	"admin_archive_execute":             contract("admin_archive_status", "admin_archive_status", "idempotency_key"),
	"admin_archive_reconcile":           contract("admin_archive_status", "admin_archive_status", "idempotency_key"),
	"project_lease_admin_recover":       replayable(contract("project_lease_admin_recovery_status", "project_lease_admin_recovery_status", "idempotency_key")),
	"project_run":                       contract("job_status", "job_cancel", "idempotency_key"),
	"project_onboard":                   contract("project_onboard_preview", "project_onboard", "idempotency_key"),
	"ha_service_call":                   contract("ha_check_config", "ha_service_call", "idempotency_key"),
	"roadmap_run":                       contract("roadmap_run_status", "roadmap_run_status", "idempotency_key"),
	"agent_task":                        contract("state_status", "agent_task_status", "idempotency_key"),
	"diag_release_apply":                contract("diag_release_status", "diag_release_status", "idempotency_key"),
	"release_apply":                     contract("release_apply_status", "release_apply_status", "idempotency_key"),
	"project_repo_adopt":                contract("project_repo_preview", "project_repo_preview", "idempotency_key"),
	"browser_run":                       contract("job_status", "job_cancel", "idempotency_key"),
	"project_commit":                    contract("project_lease_status", "project_lease_status", "idempotency_key"),
	"project_git_unlock":                contract("project_lease_status", "project_lease_status", "idempotency_key"),
	"project_lease_admin_stale_release": contract("project_lease_status", "project_lease_status", "idempotency_key"),
	"workflow_checkpoint_start":         contract("workflow_checkpoint_status", "workflow_checkpoint_start", "idempotency_key"),
	"project_test":                      contract("job_status", "job_cancel", "idempotency_key"),
	"project_pipeline":                  contract("job_status", "job_cancel", "idempotency_key"),
	"mission_start":                     contract("mission_status", "mission_cancel", "idempotency_key"),
	"mission_resume":                    contract("mission_status", "mission_pause", "idempotency_key"),
	"mission_pause":                     contract("mission_status", "mission_resume", "idempotency_key"),
	"mission_cancel":                    contract("mission_status", "mission_status", "idempotency_key"),
	"project_build":                     contract("job_status", "job_cancel", "idempotency_key"),
	"project_lease_acquire":             contract("project_lease_status", "project_lease_release", "idempotency_key"),
	"project_lease_release":             contract("project_lease_status", "project_lease_acquire", "idempotency_key"),
	"project_lease_heartbeat":           contract("project_lease_status", "project_lease_release", "idempotency_key"),
	"project_deploy":                    contract("project_deploy_status", "project_deploy", "idempotency_key"),
	"broker_install":                    contract("control_path_status", "APPROVAL_REQUIRED", "idempotency_key"),
	"docker_terminal_open":              contract("docker_terminal_status", "APPROVAL_REQUIRED", "idempotency_key"),
	"docker_terminal_io":                contract("docker_terminal_status", "bounded_expiry", "idempotency_key"),
	"service_user_migrate":              contract("control_path_status", "APPROVAL_REQUIRED", "idempotency_key"),
	"project_cleanup_candidates":        contract("state_status", "APPROVAL_REQUIRED", "idempotency_key"),
	"codex_task_submit":                 contract("codex_task_status", "codex_task_cancel", "idempotency_key"),
	"codex_session_create":              contract("codex_session_creation_status", "codex_session_creation_status", "idempotency_key"),
	"codex_session_load":                contract("codex_session_creation_status", "codex_session_creation_status", "idempotency_key"),
	"codex_task_cancel":                 contract("codex_task_status", "codex_task_cancel", "session_id+queue_id"),
	"codex_intent_create":               contract("codex_intent_status", "codex_intent_cancel", "idempotency_key"),
	"codex_intent_update":               contract("codex_intent_status", "codex_intent_cancel", "idempotency_key"),
	"codex_intent_cancel":               contract("codex_intent_status", "codex_intent_cancel", "idempotency_key"),
	"state_backup":                      contract("state_backup_status", "APPROVAL_REQUIRED", "idempotency_key"),
	"state_restore_verify":              contract("state_backup_status", "state_restore_verify", "idempotency_key"),
	"mutation_approval_request":         contract("approval_status", "bounded_expiry", "idempotency_key"),
}

type probeHandler func(context.Context, map[string]any) (any, error)
type toolRegistry struct {
	catalog         map[string]*mcp.Tool
	catalogRevision string
	policyRevision  string
	gate            mutationGate
	yieldRecovery   func(context.Context, string, string, map[string]any) (WorkYieldResult, error)
	server          *mcp.Server
	audit           *audit.Logger
	store           *idempotency.Store
	approvals       *approval.Store
	leases          *projectlease.Service
	readers         map[string]probeHandler
	tools           map[string]bool
	inputs          map[string]func(map[string]any) (map[string]any, error)
	// invokers hold each tool's fully wrapped handler for tool_invoke.
	invokers map[string]toolInvoker
	// receipts stores exec_start tool-invoke compatibility results as jobs.
	receipts *jobs.Manager
	// clients records each MCP client's last tools/list.
	clients *clientCatalog
	// health feeds capability readiness; readiness caches self-tests.
	health    *healthlayer.Collector
	readiness readiness.Cache
}

func (r *toolRegistry) validate() {
	for name, readOnly := range r.tools {
		if readOnly {
			// Status probes such as self_heal_status have no mutation/replay contract.
			continue
		}
		c, ok := mutationContracts[name]
		if !ok {
			panic("missing mutation contract: " + name)
		}
		if err := c.validate(); err != nil {
			panic(err)
		}
		if r.readers[c.Probe] == nil {
			panic("missing read-only probe for " + name)
		}
		if !c.Irreversible && c.Recovery != "bounded_expiry" {
			if _, ok := r.tools[c.Recovery]; !ok {
				panic("missing compensation tool for " + name)
			}
		}
	}
}
func object(v any) (map[string]any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	err = json.Unmarshal(raw, &out)
	return out, err
}
func retryKey(c mutationContract, in map[string]any) (string, error) {
	parts := strings.Split(c.Key, "+")
	values := make([]string, 0, len(parts))
	for _, field := range parts {
		v, ok := in[field].(string)
		if !ok || strings.TrimSpace(v) == "" {
			return "", fmt.Errorf("%s is required by mutation contract", field)
		}
		values = append(values, v)
	}
	key := strings.Join(values, "\n")
	if len(key) > 256 || strings.ContainsRune(key, 0) {
		return "", errors.New("mutation retry key exceeds 256 bytes")
	}
	return key, nil
}

type contractEvidence struct {
	Probe    string         `json:"probe"`
	SHA256   string         `json:"sha256,omitempty"`
	State    string         `json:"state"`
	Snapshot map[string]any `json:"snapshot,omitempty"`
}
type contractReceipt[T any] struct {
	Output T                `json:"output"`
	Before contractEvidence `json:"before"`
	After  contractEvidence `json:"after"`
}

func (r *toolRegistry) evidence(ctx context.Context, name string, in, out map[string]any, before bool) (contractEvidence, error) {
	c := mutationContracts[name]
	probe := c.Probe
	args := map[string]any{}
	if name == "exec_start" {
		raw, err := json.Marshal(in)
		var command ExecStartInput
		if err != nil || json.Unmarshal(raw, &command) != nil {
			return contractEvidence{}, errors.New("invalid compatibility probe input")
		}
		if isArchiveCompat(name, in) {
			request, err := archiveCompatRequest(command)
			if err != nil {
				return contractEvidence{}, err
			}
			probe = "admin_archive_status"
			in = map[string]any{"session_id": request.SessionID, "scope": request.Scope}
		}
		if isCodexSessionCompat(name, in) {
			request, err := codexSessionCompatRequest(command)
			if err != nil {
				return contractEvidence{}, err
			}
			probe = "codex_session_creation_status"
			in = map[string]any{"admin_session_id": request.AdminSessionID, "creation_key": request.CreationKey, "load_key": request.LoadKey}
		}
		if (command.Command == "mcpshka" || command.Command == "/usr/local/bin/mcpshka") && len(command.Args) > 0 && command.Args[0] == "executor-canary" {
			_, request, err := executorCanaryRequest(command)
			if err != nil {
				return contractEvidence{}, err
			}
			probe = "executor_runtime_status"
			in = map[string]any{"permit_id": request.PermitID, "launch_id": request.LaunchID, "workdir": request.Workdir}
		}
		if (command.Command == "mcpshka" || command.Command == "/usr/local/bin/mcpshka") && len(command.Args) > 0 && command.Args[0] == "integration-worker" {
			request, err := integrationWorkerCompatInput(command)
			if err != nil {
				return contractEvidence{}, err
			}
			probe = "integration_worker_status"
			if request.Action == "launch" {
				probe = "integration_approval_status"
			}
			if request.Action == "abort" {
				probe = "integration_recovery_status"
			}
			in = map[string]any{"permit_id": request.PermitID, "approval_id": request.ApprovalID, "workdir": request.Workdir}
		}
		if (command.Command == "mcpshka" || command.Command == "/usr/local/bin/mcpshka") && len(command.Args) > 0 && command.Args[0] == "integration-recover" {
			request, err := integrationRecoveryCompatInput(command)
			if err != nil {
				return contractEvidence{}, err
			}
			// A transport receipt is not the integration outcome. The same
			// fixed root claim is observed before, after and on cold probes.
			probe = "integration_recovery_status"
			in = map[string]any{"permit_id": request.PermitID, "approval_id": request.ApprovalID, "workdir": request.Workdir}
		}
	}
	switch probe {
	case "cloud_task_status":
		args["id"] = in["id"]
	case "diag_investigation_status":
		id, _ := in["id"].(string)
		if !before && id == "" {
			id, _ = out["id"].(string)
		}
		if id == "" {
			probe = "state_status"
		} else {
			args["id"] = id
		}
	case "rescue_status":
		if !before {
			id, _ := out["id"].(string)
			if id == "" {
				if key, ok := in["idempotency_key"].(string); ok {
					sum := sha256.Sum256([]byte(key))
					id = hex.EncodeToString(sum[:16])
				}
			}
			if id != "" {
				args["request_id"] = id
			}
		}
	case "artifact_upload_status":
		if before && name == "artifact_upload_begin" {
			probe = "state_status"
		} else {
			args["id"] = in["id"]
			if !before && name == "artifact_upload_begin" {
				args["id"] = out["id"]
			}
		}
	case "storage_auth_status":
		args["provider"] = in["provider"]
	case "docker_smoke_status":
		// The run id is derived by the broker; before it there is nothing to
		// probe by id, and the before-probe refused every start in 0.1.186.
		if before {
			probe = "state_status"
		} else {
			args["id"] = out["id"]
		}
	case "mission_status":
		if !(before && name == "mission_start") {
			args["id"] = in["id"]
			if name == "mission_start" {
				args["id"] = out["id"]
			}
		}
	case "approved_task_status":
		switch {
		case before && name == "approved_task_prepare":
			probe = "state_status"
		case name == "approved_task_prepare":
			args["id"] = out["id"]
		default:
			args["id"] = in["id"]
		}
	case "storage_transfer_status", "backup_status":
		if before {
			probe = "storage_providers"
		} else {
			args["id"] = out["id"]
		}
	case "network_stage_status", "control_path_status", "state_status":
	case "service_status":
		args["service"] = in["service"]
	case "docker_status":
		args["container"] = in["container"]
	case "root_task_status":
		args["task_id"] = in["task_id"]
	case "project_lease_admin_recovery_status", "project_lease_admin_fence_preview":
		args["path"] = in["path"]
		args["session_id"] = in["session_id"]
	case "executor_admin_stale_preview":
		args["session_id"] = in["session_id"]
	case "admin_session_status":
		args["session_id"] = in["session_id"]
		if !before {
			if id, ok := out["session_id"].(string); ok && id != "" {
				args["session_id"] = id
			}
		}
	case "fs_read":
		args["path"] = in["path"]
		args["limit"] = 1024
	case "fs_stat":
		args["path"] = in["path"]
	case "release_apply_status", "diag_release_status":
		// Without the version the before-probe refused and both installs
		// were unusable through the contract (BUG-20261023-75).
		args["version"] = in["version"]
	case "roadmap_run_status":
		args["path"] = in["path"]
	case "project_lease_status", "project_onboard_preview":
		args["path"] = in["path"]
	case "workflow_checkpoint_status":
		if before {
			probe = "state_status"
		} else {
			args["workflow_id"] = in["workflow_id"]
		}
	case "workflow_status":
		if before && name == "workflow_start" {
			probe = "state_status"
		} else {
			args["id"] = in["id"]
		}
	case "codex_intent_status":
		args["id"] = in["id"]
	case "codex_task_status":
		args["session_id"] = in["session_id"]
		if name == "codex_task_submit" {
			if key, ok := in["idempotency_key"].(string); ok {
				sum := sha256.Sum256([]byte(key))
				args["request_id"] = hex.EncodeToString(sum[:16])
			}
		}
		if id, ok := in["queue_id"].(string); ok && id != "" {
			args["queue_id"] = id
		}
		if !before {
			for _, field := range []string{"queue_id", "turn_id"} {
				if id, ok := out[field].(string); ok && id != "" {
					args[field] = id
				}
			}
		}
	case "docker_terminal_status":
		args["id"] = in["id"]
		args["container"] = in["container"]
		if !before && name == "docker_terminal_open" {
			args["id"] = out["id"]
		}
	case "state_backup_status":
		id, _ := in["backup_id"].(string)
		if id == "" && !before {
			key, ok := in["idempotency_key"].(string)
			if !ok || key == "" {
				return contractEvidence{}, errors.New("backup probe requires backup_id or retry key")
			}
			sum := sha256.Sum256([]byte(key))
			id = hex.EncodeToString(sum[:16])
		}
		if id == "" {
			probe = "state_status"
		} else {
			args["backup_id"] = id
		}
	case "job_status":
		id, _ := in["job_id"].(string)
		if id == "" && !before {
			id, _ = out["id"].(string)
			if job, ok := out["job"].(map[string]any); ok {
				id, _ = job["id"].(string)
			}
		}
		if id == "" {
			probe = "state_status"
		} else {
			args["job_id"] = id
		}
	case "approval_status":
		id, _ := out["id"].(string)
		if before || id == "" {
			probe = "state_status"
		} else {
			args["approval_id"] = id
		}
	case "traffic_route_status":
		id, _ := out["run_id"].(string)
		if before || id == "" {
			probe = "control_path_status"
		} else {
			args["run_id"] = id
		}
	case "executor_runtime_status":
		args["permit_id"] = in["permit_id"]
		args["launch_id"] = in["launch_id"]
		args["workdir"] = in["workdir"]
	case "executor_fence_status", "integration_recovery_status", "integration_worker_status", "integration_approval_status":
		args["permit_id"] = in["permit_id"]
		args["approval_id"] = in["approval_id"]
		args["workdir"] = in["workdir"]
	case "integration_status":
		args["path"] = in["path"]
		args["id"] = in["id"]
	case "project_deploy_status":
		id, _ := out["deployment_id"].(string)
		if name == "admin_session_retire_deployment" {
			args["deployment_id"] = in["deployment_id"]
		} else if before || id == "" {
			probe = "control_path_status"
		} else {
			args["deployment_id"] = id
		}
	case "admin_archive_status":
		args["session_id"] = in["session_id"]
		args["scope"] = in["scope"]
	case "codex_session_creation_status":
		args["admin_session_id"] = in["admin_session_id"]
		args["creation_key"] = in["creation_key"]
		if in["load_key"] != nil {
			args["load_key"] = in["load_key"]
		}
	}
	handler := r.readers[probe]
	if handler == nil {
		return contractEvidence{}, errors.New("probe unavailable")
	}
	child, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	result, err := handler(child, args)
	ev := contractEvidence{Probe: probe, State: "observed"}
	if err != nil {
		ev.State = "unknown"
		return ev, err
	}
	raw, err := json.Marshal(result)
	if err != nil || len(raw) > 131072 {
		return contractEvidence{}, errors.New("probe output budget exceeded")
	}
	sum := sha256.Sum256(raw)
	ev.SHA256 = hex.EncodeToString(sum[:])
	// Preserve only short, non-secret state fields useful for compensation. Raw
	// file bytes, messages, tokens, commands and logs never enter evidence.
	if summary, e := object(result); e == nil {
		ev.Snapshot = map[string]any{}
		for _, key := range []string{"active_state", "sub_state", "state", "running", "health", "id", "exists", "sha256", "size_bytes", "version"} {
			switch v := summary[key].(type) {
			case bool, float64:
				ev.Snapshot[key] = v
			case string:
				if len(v) <= 128 {
					ev.Snapshot[key] = v
				}
			}
		}
	}

	return ev, nil
}
func requireInputKey[In any](name string, c mutationContract) {
	typ := reflect.TypeOf((*In)(nil)).Elem()
	if typ.Kind() != reflect.Struct {
		panic("mutation input must be a struct: " + name)
	}
	for _, key := range strings.Split(c.Key, "+") {
		found := false
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			if strings.Split(f.Tag.Get("json"), ",")[0] == key && f.Type.Kind() == reflect.String {
				found = true
				break
			}
		}
		if !found {
			panic("mutation input lacks contract key: " + name + "/" + key)
		}
	}
}

type MutationApprovalInput struct {
	Tool           string         `json:"tool"`
	Input          map[string]any `json:"input"`
	IdempotencyKey string         `json:"idempotency_key"`
}
type MutationProbeInput struct {
	Tool  string         `json:"tool"`
	Key   string         `json:"key"`
	Input map[string]any `json:"input,omitempty"`
}

func registerContractTools(r *toolRegistry) {
	closed := false
	addTool(r, &mcp.Tool{Name: "mutation_contracts", Description: "Compact mandatory mutation contracts: retry key, live probe, compensation or approval-gated irreversibility, output cap and before/after evidence. Job cancellation stops future execution; it cannot undo arbitrary completed command side effects.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, map[string]mutationContract, error) {
		return nil, mutationContracts, nil
	})
	addTool(r, &mcp.Tool{Name: "mutation_probe", Description: "Reconcile a durable mutation receipt without replaying its effect. PENDING remains UNKNOWN; never clears it or authorizes a new key. Optional exact input adds a bounded live resource observation. No result payloads or secrets are returned.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in MutationProbeInput) (*mcp.CallToolResult, map[string]any, error) {
		if _, ok := mutationContracts[in.Tool]; !ok {
			return nil, nil, errors.New("unknown mutation tool")
		}
		if strings.TrimSpace(in.Key) == "" || len(in.Key) > 256 || strings.ContainsRune(in.Key, 0) {
			return nil, nil, errors.New("valid retry key required")
		}
		sum := sha256.Sum256([]byte(mutationReceiptKey(ctx, in.Tool, in.Key, in.Input)))
		key := "contract:" + hex.EncodeToString(sum[:])
		status, err := r.store.Lookup(key)
		if errors.Is(err, os.ErrNotExist) {
			// A principal-scoped receipt must not be distinguishable from a
			// foreign principal's receipt through this read-only probe.
			// Keep explicit not_found only for ordinary unscoped operations.
			if exclusiveYield(in.Tool, in.Input) || isRecoveryCompat(in.Tool, in.Input) || isIntegrationMutation(in.Tool, in.Input) {
				return nil, nil, errors.New("principal-scoped mutation receipt unavailable")
			}
			return nil, map[string]any{"outcome": "not_found", "retry_allowed": false, "message": "No durable receipt found; reconcile the resource before any mutation."}, nil
		}
		if err != nil {
			return nil, nil, err
		}
		if status.Operation != "contract/"+in.Tool {
			return nil, nil, errors.New("receipt tool mismatch")
		}
		out := map[string]any{"receipt": status, "outcome": "UNKNOWN", "retry_allowed": false}
		if in.Tool == "admin_session_retire_deployment" && status.State == idempotency.Failed && strings.HasPrefix(status.Error, retirementRejectedBeforeWorker) {
			out["outcome"] = "rejected_before_execution"
		}
		if status.State == idempotency.Completed {
			out["outcome"] = "handler_completed"
		}
		var receipt contractReceipt[map[string]any]
		_, err = r.store.ReadResult(key, status.Operation, status.Fingerprint, &receipt)
		if err != nil {
			return nil, nil, err
		}
		// If the server died after the existing handler saved its result but
		// before the outer receipt, recover only safe resource handles. Never
		// rerun the handler or expose its result/lease/approval secrets.
		if status.State != idempotency.Completed {
			if in.Tool == "project_deploy" {
				if inner, e := r.store.Lookup(in.Key); e == nil && inner.Operation == reservedDeployOperation {
					if id, e := reservedDeploymentID(in.Key, inner); e == nil {
						receipt.Output = map[string]any{"deployment_id": id}
					}
				}
			}
			if inner, e := r.store.Lookup(in.Key); e == nil && inner.Operation == in.Tool && inner.State == idempotency.Completed {
				if _, e = r.store.ReadResult(in.Key, inner.Operation, inner.Fingerprint, &receipt.Output); e == nil {
					out["handler_receipt"] = "completed"
				}
			} else if e == nil && inner.Operation == in.Tool && inner.State == idempotency.Failed && inner.Fingerprint != "" {
				// runIdempotent keeps unknown-outcome errors PENDING, so a
				// FAILED handler receipt is a definite refusal: a missing
				// parent directory left fs_write UNKNOWN forever (BUG-20261023-70).
				var class *classifiedError
				if !errors.As(classifyFailure(errors.New(inner.Error)), &class) || class.class != FailFencedUnknown {
					out["handler_receipt"] = "failed"
					out["handler_error"] = strings.ToValidUTF8(inner.Error[:min(len(inner.Error), 512)], "")
					out["outcome"] = "handler_failed"
					out["retry_allowed"] = true
					out["message"] = "The handler refused without effect: fix the cause and repeat with a NEW idempotency_key (the old key replays the failure)."
				}
			}
		}
		recoveryInputMatches := false
		if exclusiveYield(in.Tool, in.Input) && len(in.Input) > 0 {
			if normalize := r.inputs[in.Tool]; normalize != nil {
				if exact, e := normalize(in.Input); e == nil {
					delete(exact, "contract_approval_token")
					exact["_yield_owner"] = uploadOwner(ctx)
					fp, e := idempotency.Fingerprint(in.Tool, exact)
					recoveryInputMatches = e == nil && fp == status.Fingerprint
				}
			}
		}
		if status.State != idempotency.Completed && exclusiveYield(in.Tool, in.Input) && r.yieldRecovery != nil && recoveryInputMatches {
			if proof, e := r.yieldRecovery(ctx, in.Tool, in.Key, in.Input); e == nil {
				receipt.Output, _ = object(proof)
				out["handler_receipt"] = "atomic_yield_proof"
				out["outcome"] = "release_committed"
			}
		}
		handles := map[string]any{}
		for _, field := range []string{"id", "deployment_id", "run_id", "backup_id", "queue_id", "session_id", "yield_id"} {
			if value, ok := receipt.Output[field].(string); ok && len(value) <= 128 {
				handles[field] = value
			}
		}
		if job, ok := receipt.Output["job"].(map[string]any); ok {
			if value, ok := job["id"].(string); ok && len(value) <= 128 {
				handles["job_id"] = value
			}
		}
		if len(handles) > 0 {
			out["handles"] = handles
		}
		out["before"] = receipt.Before
		out["after"] = receipt.After
		if len(in.Input) > 0 {
			evidence, e := r.evidence(ctx, in.Tool, in.Input, receipt.Output, false)
			out["live"] = evidence
			if e != nil {
				out["live_state"] = "UNKNOWN"
			}
		}
		return nil, out, nil
	})
	addTool(r, &mcp.Tool{Name: "mutation_approval_request", Description: "Request, never grant, a one-time administrative approval bound to an exact irreversible tool payload. Use approval_status; a trusted local administrator grants through the existing approval CLI.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in MutationApprovalInput) (*mcp.CallToolResult, approval.Request, error) {
		c, ok := mutationContracts[in.Tool]
		if !ok || !c.Irreversible {
			return nil, approval.Request{}, errors.New("tool is not approval-gated irreversible")
		}
		normalize := r.inputs[in.Tool]
		if normalize == nil {
			return nil, approval.Request{}, errors.New("target tool not registered")
		}
		normalized, err := normalize(in.Input)
		if err != nil {
			return nil, approval.Request{}, err
		}
		payload := make(map[string]any, len(normalized))
		for k, v := range normalized {
			if k != "contract_approval_token" {
				payload[k] = v
			}
		}
		if isDockerTerminal(in.Tool) {
			payload["_terminal_owner"] = uploadOwner(ctx)
		}
		raw, err := json.Marshal(payload)
		if err != nil || len(raw) > 32768 {
			return nil, approval.Request{}, errors.New("approval payload budget exceeded")
		}
		if _, err = retryKey(c, payload); err != nil {
			return nil, approval.Request{}, err
		}
		fp, err := idempotency.Fingerprint(in.Tool, payload)
		if err != nil {
			return nil, approval.Request{}, err
		}
		out, err := r.approvals.RequestWithPlan("mcp:"+in.Tool, []string{fp}, "/root/repos/mcpshka", fp, approval.DefaultTTL)
		return nil, out, err
	})
}

func mutationReceiptKey(ctx context.Context, name, key string, input map[string]any) string {
	if strings.HasPrefix(name, "storage_") || strings.HasPrefix(name, "backup_") || name == "knowledge_import_chat" {
		return yieldHash(uploadOwner(ctx) + "\x00" + name + "\x00" + key)
	}
	if isDockerTerminal(name) {
		return yieldHash(uploadOwner(ctx) + "\x00" + name + "\x00" + key)
	}
	if exclusiveYield(name, input) || isRecoveryCompat(name, input) || isIntegrationMutation(name, input) {
		return yieldHash(uploadOwner(ctx) + "\x00" + name + "\x00" + key)
	}
	return uploadReceiptKey(ctx, name, key, input)
}
