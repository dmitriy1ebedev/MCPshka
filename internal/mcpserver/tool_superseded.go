package mcpserver

import "strings"

// supersededTools are duplicates kept callable for clients with a cached
// catalog; tool_resolve no longer offers them and nothing may route to them
// (TestToolCatalogLint). Remove one once tool_usage shows no calls: 0.11.3
// removed docker_restart, service_restart and service_logs (MCP-163; use
// docker_action/service_action action=restart and journal_read).
// 0.11.8 (tool audit, owner 12.11.2026): duplicates are not deleted, they
// go here — «копилка»: out of tools/list, callable by name, recorded in
// memory («копилка инструментов») so nobody writes them again.
var supersededTools = map[string]string{"idempotency_status": "mutation_probe", "knowledge_read": "memory_recall", "project_detect": "project_context",
	// 0.12.0: the storage_connect page takes app keys and tokens in the browser; rename is the same operation as move.
	"storage_oauth_app_set": "storage_connect", "storage_auth_accept": "storage_connect", "storage_rename": "storage_move"}

// resolveOnlyPrefixes are specialist families with no call since the usage
// ledger started (08.11, MCP-163): agent_task drives Codex and cloud agents,
// the admin recovery tools are reached from the next_safe_action of a failure.
// They stay registered and callable by name, through tool_invoke and
// tool_resolve, but tools/list no longer carries them, so a chat client sees a
// shorter catalog without losing a function; tool_usage keeps counting calls.
var resolveOnlyPrefixes = []string{
	"codex_", "cloud_agent_", "cloud_task_", "cloud_fanin",
	"project_lease_admin_fence_", "project_lease_admin_recover",
	"executor_admin_stale_", "executor_fence", "workflow_checkpoint_",
	"git_provider_query", // MCP-184: detailed provider reads stay resolvable, not exposed by default
	"plugin_",            // MCP-187: hub tools via tool_resolve/tool_invoke (rules п.3), catalog stays ≤ 250
}

// hiddenTool reports a tool kept out of tools/list (superseded or resolve-only).
func hiddenTool(name string) bool {
	if _, ok := supersededTools[name]; ok {
		return true
	}
	for _, p := range resolveOnlyPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

func supersededNote(name string) string {
	if to, ok := supersededTools[name]; ok {
		return "Устарело (дубль): используйте " + to + ". "
	}
	return ""
}
