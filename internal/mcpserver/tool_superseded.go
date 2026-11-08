package mcpserver

// supersededTools are duplicates kept callable for clients with a cached
// catalog; tool_resolve no longer offers them and nothing may route to them
// (TestToolCatalogLint). Remove one once tool_usage shows no calls.
var supersededTools = map[string]string{
	"docker_restart":  "docker_action",  // action=restart accepts the restart allowlist
	"service_restart": "service_action", // action=restart accepts the restart allowlist
	"service_logs":    "journal_read",   // same journal, plus next_cursor paging
}

func supersededNote(name string) string {
	if to, ok := supersededTools[name]; ok {
		return "Устарело (дубль): используйте " + to + ". "
	}
	return ""
}
