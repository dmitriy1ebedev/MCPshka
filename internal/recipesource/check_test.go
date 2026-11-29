package recipesource

import (
	"errors"
	"testing"
)

func TestCheckoutRequiresExactLinkedObjectStore(t *testing.T) {
	const repo = "/root/repos/project"
	const worktree = "/root/repos/wt/project-feature"
	for _, tc := range []struct {
		name, path, resolved, linked string
		fail                         bool
	}{
		{"linked", worktree, worktree, repo, false},
		{"foreign repo", worktree, worktree, "/root/repos/foreign", true},
		{"alias", worktree, "/root/repos/wt/other", repo, true},
		{"nested input", "/root/repos/project/nested", "/root/repos/project/nested", repo, true},
		{"removed", worktree, "", repo, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Checkout(repo, tc.path, func(string) (string, error) {
				if tc.resolved == "" {
					return "", errors.New("missing")
				}
				return tc.resolved, nil
			}, func(string) string { return tc.linked })
			if (err != nil) != tc.fail || !tc.fail && got != worktree {
				t.Fatalf("checkout=%q err=%v", got, err)
			}
		})
	}
}
