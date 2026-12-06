package projectctx

import "mcpshka/internal/gitops"

func (out *Context) observeWorktree(git *gitops.Service) {
	registry, err := git.Worktree(gitops.WorktreeInput{Op: "list", Path: out.Root})
	if err != nil {
		out.Warnings = append(out.Warnings, "worktree_registry_unavailable")
		return
	}
	for _, entry := range registry.Worktrees {
		if entry.Path != out.Root {
			continue
		}
		out.Worktree = &entry
		if (out.Revision != "" && entry.Head != out.Revision) ||
			(entry.Branch != "" && out.Git.Root != "" && entry.Branch != out.Git.Branch) {
			out.Warnings = append(out.Warnings, "worktree_registry_mismatch")
		}
		return
	}
	out.Warnings = append(out.Warnings, "worktree_registry_mismatch")
}
