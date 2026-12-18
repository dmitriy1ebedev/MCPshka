package projectctx

import (
	"fmt"

	"mcpshka/internal/gitops"
)

func (out *Context) observeWorktree(git *gitops.Service) {
	registry, err := git.Worktree(gitops.WorktreeInput{Op: "list", Path: out.Root})
	if err != nil {
		out.Warnings = append(out.Warnings, "worktree_registry_unavailable")
		return
	}
	out.Linked = git.LinkedAhead(out.Root, registry.Worktrees, 5)
	if len(out.Linked) > 0 {
		out.Warnings = append(out.Warnings, "newer_work_in_linked_worktree")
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

// linkedNext tells the agent where the newest work lives before it starts
// over from this checkout.
func linkedNext(out Context) string {
	l := out.Linked[0]
	return fmt.Sprintf("newer work: worktree %s (branch %s, %d commits not in this HEAD, last %s «%s») — continue there with project_context path=%s unless the task says otherwise", l.Path, l.Branch, l.Ahead, l.CommittedAt, l.Subject, l.Path)
}
