// Package gitclone exposes git_provider_clone (MCP-305): onboarding a
// project that lives only on GitHub/GitVerse/MosHub.
package gitclone

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/gitcontrol"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/tooldef"
)

// Register installs git_provider_clone; authenticate admits only the owner's active Face ID session.
func Register(add func(tooldef.Def), m *jobs.Manager, store *idempotency.Store, authenticate gitcontrol.Auth, who gitcontrol.Principal) {
	add(tooldef.New(&mcp.Tool{Name: "git_provider_clone", Description: "Face ID: fill the empty /root/repos/<name> that project_repo_adopt created from the exact GitHub/GitVerse/MosHub repository (onboarding a project that lives only on a provider). Never overwrites: a non-empty directory is refused.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, _ *mcp.CallToolRequest, in gitcontrol.CloneInput) (*mcp.CallToolResult, jobs.Snapshot, error) {
		v, e := gitcontrol.Clone(ctx, in, m, store, authenticate, who)
		return nil, v, e
	}))
}
