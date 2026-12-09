package mcpserver

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/gitcontrol"
	"mcpshka/internal/jobs"
	"mcpshka/internal/tools/gitclone"
)

func registerGitProviderTools(r *toolRegistry) {
	addTool(r, &mcp.Tool{Name: "git_provider_query", Description: "Read typed GitHub/GitVerse/MosHub repository metadata, authenticated identity, branches, supported actions, CI, GitHub release/tag readback, and exact branch cleanup preview. No arbitrary URL or token.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, in gitcontrol.QueryInput) (*mcp.CallToolResult, map[string]any, error) {
		v, e := gitcontrol.Query(ctx, in)
		return nil, v, e
	})
	addTool(r, &mcp.Tool{Name: "git_provider_change", Description: "Owner-approved typed GitHub/GitVerse/MosHub repository creation/update/collaborator and GitHub forks, pinned stable releases, or branch cleanup with exact SHA and verified archive, protected credentials and read-back.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, _ *mcp.CallToolRequest, in gitcontrol.ChangeInput) (*mcp.CallToolResult, gitcontrol.ChangeResult, error) {
		v, e := gitcontrol.Change(ctx, in, r.store, requireActiveAdmin, adminOwner)
		return nil, v, e
	})
}
func registerGitProviderPush(r *toolRegistry, m *jobs.Manager) {
	gitclone.Register(r.install, m, r.store, requireActiveAdmin, adminOwner)
	addTool(r, &mcp.Tool{Name: "git_provider_push", Description: "FaceID+leased bounded Git HEAD push: exact registered HTTPS remote, history scan, no force and remote SHA verification.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, _ *mcp.CallToolRequest, in gitcontrol.PushInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		v, e := gitcontrol.Push(ctx, in, m, r.store, requireActiveAdmin, adminOwner)
		return nil, v, e
	})
}
