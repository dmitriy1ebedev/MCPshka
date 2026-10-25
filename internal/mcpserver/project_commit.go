package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/gitops"
	"mcpshka/internal/projectlease"
)

type ProjectCommitInput struct {
	Path           string   `json:"path" jsonschema:"repository or worktree under /root/repos"`
	LeaseToken     string   `json:"lease_token" jsonschema:"current project_lease_acquire token of this repository"`
	Files          []string `json:"files" jsonschema:"1..200 repo-relative paths to commit; nothing else is committed"`
	Message        string   `json:"message" jsonschema:"commit message"`
	IdempotencyKey string   `json:"idempotency_key"`
}

func registerProjectCommit(r *toolRegistry, git *gitops.Service, leases *projectlease.Service) {
	addTool(r, &mcp.Tool{Name: "project_commit", Description: "Commit exactly the listed files with a message as the service user, under your project lease (no hooks, no other staged paths). For clients that refuse raw git: edit with fs_write/fs_patch, then project_commit, then project_test on the new HEAD. Returns the commit SHA and stat.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectCommitInput) (*mcp.CallToolResult, gitops.CommitResult, error) {
		out, err := runIdempotent(r.store, in.IdempotencyKey, "project_commit", in, func() (gitops.CommitResult, error) {
			if _, err := leases.ValidateHolder(in.Path, in.LeaseToken); err != nil {
				return gitops.CommitResult{}, err
			}
			return git.Commit(in.Path, in.Files, in.Message)
		})
		return nil, out, err
	})
}
