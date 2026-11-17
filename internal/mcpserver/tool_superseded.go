package mcpserver

// supersededTools are duplicates kept callable for clients with a cached
// catalog; tool_resolve no longer offers them and nothing may route to them
// (TestToolCatalogLint). Remove one once tool_usage shows no calls: 0.11.3
// removed docker_restart, service_restart and service_logs (MCP-163; use
// docker_action/service_action action=restart and journal_read).
// 0.11.8 (tool audit, owner 12.11.2026): duplicates are not deleted, they
// go here — «копилка»: out of tools/list, callable by name, recorded in
// memory («копилка инструментов») so nobody writes them again.
var supersededTools = map[string]string{"fs_read_many": "fs_read", "idempotency_status": "mutation_probe", "knowledge_read": "memory_recall", "project_detect": "project_context",
	// 0.12.0: the storage_connect page takes app keys and tokens in the browser; rename is the same operation as move.
	"storage_oauth_app_set": "storage_connect", "storage_auth_accept": "storage_connect", "storage_rename": "storage_move"}

// listedTools is the whole tools/list of the full catalog since 0.14.0 (owner
// 15.11.2026 «каталог ~50, остальное через tool_invoke»; MCP-044, MCP-163):
// the widest and busiest tools by tool_usage (total_calls since 08.11), one
// per job a chat does. Every other tool stays registered, callable by name,
// offered by tool_resolve and reached through tool_invoke/code_run with the
// same policy, Face ID, lease and receipts; tool_usage keeps counting it.
// Promote a tool here only when chats call it through tool_invoke daily.
var listedTools = map[string]bool{
	// discovery and gateway
	"capabilities_bootstrap": true, "tool_resolve": true, "tool_invoke": true, "code_run": true, "mcpshka_guide": true,
	// files and git
	"fs_read": true, "fs_patch": true, "fs_write": true, "fs_find": true, "fs_list": true, "git_status": true, "git_diff": true,
	// jobs
	"job_wait": true, "job_output": true, "job_status": true, "job_cancel": true, "exec_start": true,
	// project work
	"project_context": true, "project_test": true, "project_commit": true, "project_verify": true, "project_pipeline": true,
	"project_lease_acquire": true, "project_lease_heartbeat": true, "project_lease_release": true, "project_lease_status": true,
	// roadmap, issues, memory
	"roadmap_next": true, "roadmap_close": true, "phase_gate": true, "phase_checkpoint_record": true,
	"issue_list": true, "issue_get": true, "issue_create": true, "issue_update": true, "issue_accept": true,
	"memory_recall": true, "memory_write": true,
	// CI and release
	"forge_ci": true, "integration_status": true, "release_local": true, "release_apply": true, "release_apply_status": true,
	// owner approval and agents
	"admin_session_status": true, "admin_session_begin": true, "approved_task_status": true, "agent_task": true, "agent_task_status": true,
	// host and home
	"host_triage": true, "diag_health": true, "service_status": true, "journal_read": true, "ha_state": true, "ha_service_call": true,
}

// hiddenTool reports a tool kept out of tools/list (superseded or not listed).
func hiddenTool(name string) bool {
	if _, ok := supersededTools[name]; ok {
		return true
	}
	return !listedTools[name]
}

func supersededNote(name string) string {
	if to, ok := supersededTools[name]; ok {
		return "Устарело (дубль): используйте " + to + ". "
	}
	return ""
}
