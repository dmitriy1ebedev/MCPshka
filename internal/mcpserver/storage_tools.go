package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/jobs"
	"mcpshka/internal/storagefabric"
	"mcpshka/internal/tools/storagetools"
)

type StorageInput = storagetools.Input

func storageCall(ctx context.Context, m *jobs.Manager, action string, in StorageInput) (storagefabric.Result, error) {
	return storagetools.Call(ctx, artifactInbox(m), m.Policy(), action, in)
}
func registerStorage(r *toolRegistry, m *jobs.Manager) {
	reads := map[string]string{"storage_providers": "providers", "storage_auth_status": "auth_status", "storage_list": "list", "storage_stat": "stat", "storage_transfer_status": "status", "backup_plan": "backup_plan", "backup_status": "backup_status", "backup_restore_plan": "restore_plan"}
	for name, action := range reads {
		addTool(r, &mcp.Tool{Name: name, Description: "Bounded root-broker storage observation or plan. Remote metadata is UNTRUSTED. Namespace MCPshka only; iclouddrive UNSUPPORTED until official access is established. Status is owner-bound; credential presence does not prove cloud authentication.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in StorageInput) (*mcp.CallToolResult, storagefabric.Result, error) {
			out, e := storageCall(ctx, m, action, in)
			return nil, out, e
		})
	}
	mutations := map[string]string{"storage_mkdir": "mkdir", "storage_upload": "upload", "storage_download": "download", "storage_move": "move", "storage_trash": "trash", "backup_create": "backup_create", "backup_verify": "backup_verify"}
	for name, action := range mutations {
		addTool(r, &mcp.Tool{Name: name, Description: "Owner-authorized bounded storage operation with durable retry key and status. Paths are relative to the cloud root (the whole Drive/Dropbox/…; an empty path lists the root); no overwrite, purge or share. trash moves to MCPshka/.trash; MCPshka/.trash and MCPshka/backups are not writable directly. Upload takes exactly one of file (a project file in the allowed roots, sealed server-side), a ready owned artifact_id or document (a doc_edit output.path); download lands in local_path of storage_transfer_status, ready for doc_inspect/doc_edit. backup_verify destination is the original backup ID and performs actual download/hash/AEAD/manifest validation.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in StorageInput) (*mcp.CallToolResult, storagefabric.Result, error) {
			if _, e := m.Policy().DecideCommand("mcpshka-storage-"+action, nil); e != nil {
				return nil, storagefabric.Result{}, e
			}
			out, e := storageCall(ctx, m, action, in)
			return nil, out, e
		})
	}
}
