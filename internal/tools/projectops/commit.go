package projectops

import (
	"context"
	"fmt"
	"mcpshka/internal/authn"
	"mcpshka/internal/effectreconcile"
	"mcpshka/internal/failure"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/toolcontract"
	"mcpshka/internal/tooldef"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/gitops"
	"mcpshka/internal/projectlease"
)

type ProjectCommitInput struct {
	Path           string            `json:"path" jsonschema:"repository or worktree under /root/repos"`
	LeaseToken     string            `json:"lease_token" jsonschema:"current project_lease_acquire token of this repository"`
	Files          []string          `json:"files" jsonschema:"1..200 repo-relative paths to commit (a file already gone from the working tree is committed as its deletion); nothing else is committed"`
	Delete         []string          `json:"delete,omitempty" jsonschema:"repo-relative files to remove from the working tree and commit as deleted (no rm or raw git needed); counted with files"`
	ExpectedFiles  map[string]string `json:"expected_files,omitempty" jsonschema:"optional complete map from files to SHA-256 of the reviewed raw bytes or DELETED for an already-absent file; checks the prospective commit index"`
	Message        string            `json:"message" jsonschema:"commit message"`
	IdempotencyKey string            `json:"idempotency_key,omitempty"`
}

func RegisterCommit(add func(tooldef.Def), store *idempotency.Store, git *gitops.Service, leases *projectlease.Service) {
	add(tooldef.New(&mcp.Tool{Name: "project_commit", Description: "Commit exactly the listed files (and delete: files to remove) with a message as the service user, under your project lease (repository hooks disabled, other staged paths preserved). Supply expected_files to check the exact prospective Git index; use DELETED in files for removals that are already absent. Waits up to 45 seconds for the commit SHA and stat. If next is returned, call again with the original arguments and the retry key from next.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectCommitInput) (*mcp.CallToolResult, toolcontract.ProjectCommitResult, error) {
		owner := authn.Owner(ctx)
		marker := effectreconcile.CommitMarker(owner, in.IdempotencyKey)
		out, err := effectreconcile.Run(ctx, store, in.IdempotencyKey, "project_commit", in.IdempotencyKey, owner, in, func() (effectreconcile.Target, string, error) {
			root, err := git.RepoRoot(in.Path)
			if err != nil {
				return effectreconcile.Target{}, "", err
			}
			head, _ := gitops.CommitHEAD(root)
			return effectreconcile.Target{Kind: "git-ref", Name: root, Action: marker}, head, nil
		}, effectreconcile.CommitProbe, func() (gitops.CommitResult, error) {
			// Keep the interactive writer fence for the entire commit, not just
			// the preflight. Otherwise a concurrent fs_patch can run after
			// ValidateHolder and before the Git index/worktree snapshot (MCP-217).
			var committed gitops.CommitResult
			entered := false
			err := leases.WithInteractiveHolder(in.Path, in.LeaseToken, func() error {
				entered = true
				root, e := git.RepoRoot(in.Path)
				if e != nil {
					return failure.Rejected("COMMIT_REPOSITORY_UNVERIFIED", "project_commit", "repository could not be verified", e)
				}
				if e := verifyCommitSources(root, in.Files, in.Delete, in.ExpectedFiles); e != nil {
					return failure.Rejected("COMMIT_INPUT_UNVERIFIED", "project_commit", "commit source checks rejected before Git mutation", e)
				}
				// expected_files is the caller's own reviewed pin and wins.
				if in.ExpectedFiles == nil {
					if changed := leases.ForeignChanges(root, in.LeaseToken, in.Files); len(changed) > 0 {
						return failure.Rejected("COMMIT_FOREIGN_CHANGE", "project_commit", fmt.Sprintf("HOLD (MCP-217): %s changed after your last fs_write/fs_patch under this lease — another writer? fs_read them and re-apply, or pass expected_files for the content you reviewed", strings.Join(changed, ", ")), nil)
					}
				}
				deletes := in.Delete
				if in.ExpectedFiles != nil {
					deletes = nil
				}
				committed, e = git.CommitTracked(in.Path, in.Files, deletes, in.Message, in.ExpectedFiles, marker)
				return e
			})
			if err != nil && !entered && !failure.IsNoEffect(err) {
				refusal := failure.RejectedAs(failure.OwnerBusy, "COMMIT_ADMISSION_REFUSED", "project_commit", "commit did not enter the writer fence", err)
				refusal.NextSafeAction = failure.Action{Tool: "project_lease_status", Arguments: map[string]any{"path": in.Path}}
				return committed, refusal
			}
			return committed, err
		})
		return nil, toolcontract.ProjectCommitResult{CommitResult: out}, err
	}))
}

type ProjectWorktreeInput struct {
	gitops.WorktreeInput
	LeaseToken     string `json:"lease_token,omitempty" jsonschema:"remove: your lease token on the worktree path"`
	IdempotencyKey string `json:"idempotency_key"`
}

func RegisterWorktree(add func(tooldef.Def), store *idempotency.Store, git *gitops.Service, leases *projectlease.Service) {
	add(tooldef.New(&mcp.Tool{Name: "project_worktree", Description: "Work branch checkouts without bash: op=create makes branch+worktree from base (default main) in /root/repos/wt as the service user, op=remove drops a clean worktree under your lease (the branch stays), op=list shows them. Then project_lease_acquire on the worktree path, fs_write, project_commit.", Annotations: &mcp.ToolAnnotations{}}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectWorktreeInput) (*mcp.CallToolResult, gitops.WorktreeResult, error) {
		out, err := idempotency.Run(store, in.IdempotencyKey, "project_worktree", in, func() (gitops.WorktreeResult, error) {
			if in.Op == "remove" {
				if _, err := leases.ValidateHolder(git.WorktreePath(in.Path, in.Branch), in.LeaseToken); err != nil {
					return gitops.WorktreeResult{}, err
				}
			}
			return git.Worktree(in.WorktreeInput)
		})
		return nil, out, err
	}))
}
