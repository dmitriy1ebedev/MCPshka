package toolgroup

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var Prefixes = map[string]string{"admin": "approved_task_", "lease_recover": "project_lease_admin_", "codex_queue": "codex_queue_"}

// Retired translates names still present in cached clients.
var Retired = map[string]string{
	"fs_read_many": "fs_read", "idempotency_status": "mutation_probe",
	"knowledge_read": "memory_recall", "project_detect": "project_context",
	"storage_oauth_app_set": "storage_connect", "storage_auth_accept": "storage_connect", "storage_rename": "storage_move",
	"codex_queue_plan_preview": "codex_queue", "codex_queue_status": "codex_queue", "codex_queue_pending": "codex_queue",
	"approved_task_prepare": "admin", "approved_task_status": "admin", "approved_task_execute": "admin",
	"project_lease_admin_review": "lease_recover", "project_lease_admin_recover": "lease_recover",
	"project_lease_admin_fence_preview": "lease_recover", "project_lease_admin_fence_repair": "lease_recover",
	"project_lease_admin_stale_preview": "lease_recover", "project_lease_admin_stale_release": "lease_recover",
	"project_lease_admin_recovery_preview": "lease_recover", "project_lease_admin_recovery_status": "lease_recover",
	"project_lease_admin_force_reset": "lease_recover",
}

func RetiredError(name string) error {
	if replacement := Retired[name]; replacement != "" {
		if prefix := Prefixes[replacement]; prefix != "" {
			replacement += " action=" + strings.TrimPrefix(name, prefix)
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
