package toolgroup

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var Groups = map[string]struct {
	Prefix      string
	Description string
}{
	"admin":         {"approved_task_", "Prepare or observe a privileged operation, or choose an action for approvals, maintenance, backups and root tasks. Each action keeps its own approval and scope requirements."},
	"lease_recover": {"project_lease_admin_", "Review project lease ownership or recover an orphaned, stale, or legacy writer lease. Choose an action. Recovery plans, Face ID and writer fences apply to each action."},
}

// Retired translates names still present in cached clients. The Codex queue,
// intents and cloud tasks went in 0.27.0 R-10 (unused for a month): agents run
// through agent_task.
var Retired = map[string]string{
	"codex_queue": "agent_task", "cloud_task": "agent_task", "codex_intent": "agent_task",
	"release_apply_status": "ship", "release_prepare": "ship", "search_start": "fs_read", "search_more": "fs_read", "list_searches": "fs_read", "search_stop": "fs_read", "integration_import_github_main": "integration_ship", "release_status": "ship", "task_plan": "tool_resolve",
	"fs_read_many": "fs_read", "idempotency_status": "mutation_probe",
	"knowledge_read": "memory_recall", "project_detect": "project_context",
	"storage_oauth_app_set": "storage_connect", "storage_auth_accept": "storage_connect", "storage_rename": "storage_move",
	"codex_queue_plan_preview": "agent_task", "codex_queue_status": "agent_task", "codex_queue_pending": "agent_task",
	"cloud_task_status": "agent_task", "cloud_task_list": "agent_task",
	"codex_intent_status": "agent_task", "codex_intent_list": "agent_task",
	"codex_intent_create": "agent_task", "codex_intent_update": "agent_task", "codex_intent_cancel": "agent_task",
	"approved_task_prepare": "admin", "approved_task_status": "admin", "approved_task_execute": "admin",
	"project_lease_admin_review": "lease_recover", "project_lease_admin_recover": "lease_recover",
	"project_lease_admin_fence_preview": "lease_recover", "project_lease_admin_fence_repair": "lease_recover",
	"project_lease_admin_stale_preview": "lease_recover", "project_lease_admin_stale_release": "lease_recover",
	"project_lease_admin_recovery_preview": "lease_recover", "project_lease_admin_recovery_status": "lease_recover",
	"project_lease_admin_force_reset": "lease_recover",
	"admin_archive_execute":           "admin",
	"admin_archive_prepare":           "admin",
	"admin_archive_reconcile":         "admin",
	"admin_archive_status":            "admin",
	"admin_session_authorize_task":    "admin",
	"admin_session_retire_deployment": "admin",
	"approval_gate_status":            "admin",
	"approval_request":                "admin",
	"approval_status":                 "admin",
	"backup_create":                   "admin",
	"backup_plan":                     "admin",
	"backup_restore_plan":             "admin",
	"backup_status":                   "admin",
	"backup_verify":                   "admin",
	"executor_admin_stale_reconcile":  "admin",
	"executor_fence":                  "admin",
	"executor_fence_status":           "admin",
	"mutation_approval_request":       "admin",
	"root_task_authorize":             "admin",
	"root_task_begin_passkey":         "admin",
	"root_task_prepare":               "admin",
	"root_task_status":                "admin",
	"systemd_recovery_status":         "admin",
	"project_create":                  "admin",
	"state_backup":                    "admin",
	"state_restore_verify":            "admin",
	"integration_approval_status":     "admin",
	"control_plane_https_probe":       "admin",
	"autonomy_baseline_save":          "admin",
	"artifact_upload_cancel":          "admin",
	"codex_admission_preview":         "agent_task",
	"codex_capacity_status":           "agent_task",
	"codex_route_preview":             "agent_task",
	"codex_task_cancel":               "agent_task",
	"codex_task_status":               "agent_task",
	"codex_task_submit":               "agent_task",
	"codex_session_create":            "agent_task",
	"codex_session_creation_status":   "agent_task",
	"codex_session_load":              "agent_task",
	"codex_session_read":              "agent_task",
	"codex_sessions_list":             "agent_task",
	"cloud_agent_poll":                "agent_task",
	"cloud_agent_task":                "agent_task",
	"cloud_fanin":                     "agent_task",
	"codex_cloud_observe":             "agent_task",
}

type internalKey struct{}

// WithInternal marks the server's own steps (release queue, ship): a name
// retired for clients is still a live group child there (0.26.0/0.27.0 APPLY
// stalled on «release_apply_status удалён»).
func WithInternal(ctx context.Context) context.Context {
	return context.WithValue(ctx, internalKey{}, true)
}

func Internal(ctx context.Context) bool { return ctx.Value(internalKey{}) != nil }

func RetiredError(name string) error {
	if replacement := Retired[name]; replacement != "" {
		if prefix := Groups[replacement].Prefix; prefix != "" {
			replacement += " action=" + strings.TrimPrefix(name, prefix)
		} else if name == "release_apply_status" {
			replacement += " action=status"
		}
		return fmt.Errorf("%s удалён, используйте %s", name, replacement)
	}
	return nil
}

func RefuseRetired(toolError func(error) *mcp.CallToolResult) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/call" {
				if params, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && params != nil {
					if err := RetiredError(params.Name); err != nil {
						return toolError(err), nil
					}
				}
			}
			return next(ctx, method, req)
		}
	}
}
