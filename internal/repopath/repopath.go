// Package repopath names the repository a path under /root/repos belongs to.
package repopath

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	worktreePath = regexp.MustCompile(`^/root/repos/wt/[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
	repoPath     = regexp.MustCompile(`^/root/repos/[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
)

// Worktree is the repository /root/repos/<name> whose linked worktree
// path is ("" otherwise): its .git file points into <repo>/.git/worktrees/.
// An agent task in a worktree leases and writes that worktree only.
func Worktree(path string) string {
	if !worktreePath.MatchString(path) {
		return ""
	}
	fi, err := os.Lstat(filepath.Join(path, ".git"))
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > 4096 {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(path, ".git"))
	if err != nil {
		return ""
	}
	dir, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir: ")
	if !ok || filepath.Clean(dir) != dir || filepath.Base(filepath.Dir(dir)) != "worktrees" {
		return ""
	}
	repo := filepath.Dir(filepath.Dir(filepath.Dir(dir)))
	if filepath.Base(filepath.Dir(filepath.Dir(dir))) != ".git" || !repoPath.MatchString(repo) {
		return ""
	}
	return repo
}
