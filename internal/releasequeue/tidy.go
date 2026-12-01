package releasequeue

import (
	"time"

	"mcpshka/internal/gitops"
	"mcpshka/internal/projectlease"
)

// TidyRelease clears every merged clean worktree and branch nobody holds
// (gitops.TidyMerged), then packs git.
func TidyRelease(leases *projectlease.Service, git *gitops.Service) []string {
	notes := append(leases.AutoReleaseNotes(time.Now()), git.TidyMerged(Repo, func(dir string) string {
		if st, err := leases.Status(dir); err == nil && st.Held {
			return st.Owner
		}
		return ""
	})...)
	if err := git.Compact(Repo); err != nil {
		return append(notes, "git gc: "+err.Error())
	}
	return append(notes, "git packed")
}
