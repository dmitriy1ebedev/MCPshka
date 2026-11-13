package agents

import (
	"errors"
	"path/filepath"
	"strings"

	"mcpshka/internal/repopath"
)

// ScopeArgs are the trailing broker arguments for a task in path: the
// repository itself, or a worktree followed by the repository it belongs to.
// The broker cannot see /root/repos, so the service resolves the repository
// here and the runner checks it again before the agent starts.
func ScopeArgs(path string) ([]string, error) {
	path = filepath.Clean(path)
	if !strings.HasPrefix(path, "/root/repos/wt/") {
		return []string{path}, nil
	}
	repo := repopath.Worktree(path)
	if repo == "" {
		return nil, errors.New(path + " is not a linked worktree of a repository under /root/repos")
	}
	return []string{path, repo}, nil
}
