package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/gitops"
	"mcpshka/internal/salvage"
)

type SalvagePreviewInput struct {
	Path     string   `json:"path" jsonschema:"repository under an allowed root"`
	Base     string   `json:"base,omitempty" jsonschema:"base branch, default main"`
	Branches []string `json:"branches,omitempty" jsonschema:"branches to inspect; default all codex/ claude/ release/ agent/ branches (max 64)"`
}

// MCP-054: read-only inventory of agent branches before any handoff or pick.
func registerSalvageTool(r *toolRegistry, git *gitops.Service) {
	closed := false
	addTool(r, &mcp.Tool{
		Name:        "agent_salvage_preview",
		Description: "Read-only inventory of agent branches against the base branch by patch identity (git cherry): integrated, superseded (every change already in base — do not cherry-pick again), not_released (lists only the commits absent from base), wip (a worktree has uncommitted changes — never reset). Use before resuming, cherry-picking or shipping another agent's work.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in SalvagePreviewInput) (*mcp.CallToolResult, salvage.Report, error) {
		root, err := git.RepoRoot(in.Path)
		if err != nil {
			return nil, salvage.Report{}, err
		}
		out, err := salvage.Preview(ctx, root, in.Base, in.Branches)
		return nil, out, err
	})
}
