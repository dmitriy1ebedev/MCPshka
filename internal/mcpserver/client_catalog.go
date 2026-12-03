package mcpserver

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/catalogdigest"
	clientcatalog "mcpshka/internal/tools/clientcatalog"
	"time"
)

type ClientCatalogEntry = clientcatalog.ClientCatalogEntry
type ClientCatalogView = clientcatalog.ClientCatalogView
type ClientCatalogStatus = clientcatalog.ClientCatalogStatus
type clientCatalog = clientcatalog.Catalog
type fullCatalogKey = clientcatalog.FullCatalogKey

func newClientCatalog(path string) *clientCatalog {
	return clientcatalog.New(clientcatalog.Deps{Path: path, Now: time.Now, Hidden: hiddenTool, CoreTools: coreTools, SchemaHash: toolSchemaHash})
}

func toolSchemaHash(t *mcp.Tool) string {
	return capabilityHash(struct{ Input, Output any }{t.InputSchema, t.OutputSchema})
}
func (r *toolRegistry) capabilitySchemas() map[string]string {
	return r.snapshotRegistry().schemas()
}
func registerClientCatalogTool(r *toolRegistry) {
	clientcatalog.Register(r.install, r.clients, func() clientcatalog.Snapshot {
		view := r.snapshotRegistry()
		return clientcatalog.Snapshot{Names: view.exposedNames(), Schemas: view.schemas(), Digest: catalogdigest.Hash(view.catalog)}
	})
}

// listedTools is the stable default catalog: 34 busiest tools from the
// lifetime tool_usage ledger on 2026-11-17, plus discovery and telemetry.
// Others stay callable through tool_resolve/tool_invoke/code_run.
// HTTP ?tools=all or MCPSHKA_TOOL_CATALOG=all restores the complete catalog.
var listedTools = map[string]bool{
	"capabilities_bootstrap": true, "tool_resolve": true, "tool_invoke": true, "code_run": true,
	"mcpshka_guide": true, "tool_usage": true, "job_wait": true, "fs_read": true,
	"fs_patch": true, "job_output": true, "forge_ci": true, "project_lease_heartbeat": true,
	"exec_start": true, "admin_session_status": true, "fs_write": true, "integration_status": true,
	"project_test": true, "project_lease_acquire": true, "integration_test_prepare": true, "project_commit": true,
	"release_local": true, "project_context": true, "fs_find": true, "integration_worker_launch": true,
	"job_status": true, "diag_release_status": true, "git_status": true, "release_apply_status": true,
	"integration_worker_status": true, "project_lease_status": true, "fs_list": true, "issue_get": true,
	"agent_task_status": true, "project_lease_release": true, "ha_state": true, "exec_classify": true,
	"issue_update": true, "issue_list": true, "phase_gate": true, "approved_task_status": true,
}

func hiddenTool(name string) bool { return !listedTools[name] }
