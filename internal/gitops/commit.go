package gitops

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/archlint"
	"mcpshka/internal/failure"
	"mcpshka/internal/trust"
)

type CommitResult struct {
	Trust  trust.Label `json:"trust"`
	Root   string      `json:"root"`
	Commit string      `json:"commit"`
	Files  []string    `json:"files"`
	Stat   string      `json:"stat"`
}

// integratedRoot is the MCPshka checkout whose main moves only through
// integration_ship: a direct commit there put main ahead of the protected
// store and held the next integration (BUG-20261104-36). Other projects keep
// committing on main.
var integratedRoot = "/root/repos/mcpshka"

// CheckCommitBranch rejects protected main before callers acquire a writer.
// The commit itself repeats this check while the writer fence is held.
func CheckCommitBranch(root string) error {
	if root != integratedRoot {
		return nil
	}
	out, stderr, _, truncated, err := runBounded(root, 3*time.Second, 8192, "git",
		"-c", "safe.directory="+root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil || truncated {
		return failure.Rejected("COMMIT_BRANCH_UNVERIFIED", "gitops.CheckCommitBranch", "protected checkout branch could not be verified", commandError("git rev-parse", err, stderr))
	}
	if strings.TrimSpace(string(out)) == "main" {
		return failure.Rejected("COMMIT_INTEGRATED_MAIN", "gitops.CheckCommitBranch", "MCPshka main moves only through integration_ship: commit on a work branch (worktree), then ship it", nil)
	}
	return nil
}

// Commit records exactly files (repo-relative) with message, so an agent
// whose client refuses raw git can still check in a reviewed change. The
// caller holds the project lease; nothing outside files is committed.
func (s *Service) Commit(path string, files []string, message string) (CommitResult, error) {
	return s.CommitChanges(path, files, nil, message)
}

// CommitChanges also removes the delete paths from the working tree and
// commits their removal, so a client without raw git or rm can delete a file
// (14.11: README removal failed with «pathspec did not match»). A listed
// file already gone from the working tree is committed as a deletion.
func (s *Service) CommitChanges(path string, files, deletes []string, message string) (CommitResult, error) {
	return s.commitChanges(path, files, deletes, message, nil, "")
}

// CommitVerified checks the index prepared by Git for the requested commit.
func (s *Service) CommitVerified(path string, files []string, message string, expected map[string]string) (CommitResult, error) {
	if expected == nil {
		return CommitResult{}, errors.New("expected source hashes are required")
	}
	return s.commitChanges(path, files, nil, message, expected, "")
}

func (s *Service) commitChanges(path string, files, deletes []string, message string, expected map[string]string, marker string) (CommitResult, error) {
	refuse := func(code, message string, cause error) (CommitResult, error) {
		return CommitResult{}, failure.Rejected(code, "gitops.commitChanges", message, cause)
	}
	root, err := s.RepoRoot(path)
	if err != nil {
		return refuse("COMMIT_REPOSITORY_UNVERIFIED", "repository could not be verified", err)
	}
	msg := strings.TrimSpace(message)
	files = append(append([]string{}, files...), deletes...)
	if len(files) == 0 || len(files) > 200 || msg == "" || len(msg) > 4000 {
		return refuse("COMMIT_INPUT_INVALID", "commit needs 1..200 files and a 1..4000 byte message", nil)
	}
	for _, f := range files {
		clean := filepath.Clean(f)
		if f == "" || filepath.IsAbs(f) || clean != f || strings.HasPrefix(clean, "..") || strings.HasPrefix(clean, ".git/") || clean == ".git" {
			return refuse("COMMIT_INPUT_INVALID", fmt.Sprintf("file %q must be a clean path inside the repository", f), nil)
		}
	}
	git := func(args ...string) (string, error) {
		var env []string
		if marker != "" {
			env = []string{"GIT_REFLOG_ACTION=" + marker}
		}
		out, stderr, _, _, err := runBoundedEnv(root, 60*time.Second, 64<<10, env, "git", append([]string{"--literal-pathspecs", "-c", "safe.directory=" + root, "-c", "user.name=MCPshka", "-c", "user.email=mcpshka@localhost", "-c", "core.hooksPath=/dev/null"}, args...)...)
		if err != nil {
			return "", commandError("git "+args[0], err, stderr)
		}
		return string(out), nil
	}
	// The cap matrix at commit time, not at integration_ship (03.12).
	if v, err := archlint.CheckTree(root); err == nil && len(v) > 0 {
		return refuse("COMMIT_ARCHLINT_CAP", "archlint caps (mcpshka archlint shows the matrix): "+strings.Join(v, "; ")+": move the family to its own package", nil)
	}
	if err := CheckCommitBranch(root); err != nil {
		return CommitResult{}, err
	}
	hooks := "/dev/null"
	if expected != nil {
		hooks, err = verifiedCommitHooks(files, expected)
		if err != nil {
			return refuse("COMMIT_HOOK_UNAVAILABLE", "could not prepare commit verification", err)
		}
		defer os.RemoveAll(hooks)
	}
	var toRemove []string
	for _, f := range deletes {
		info, err := os.Lstat(filepath.Join(root, f))
		switch {
		case os.IsNotExist(err):
		case err != nil:
			return refuse("COMMIT_DELETE_UNVERIFIED", "could not inspect file to delete", err)
		case info.IsDir():
			return refuse("COMMIT_DELETE_DIRECTORY", fmt.Sprintf("delete %q is a directory: list its files", f), nil)
		default:
			toRemove = append(toRemove, f)
		}
	}
	for i, f := range toRemove {
		if err := os.Remove(filepath.Join(root, f)); err != nil && !os.IsNotExist(err) {
			if i == 0 {
				return refuse("COMMIT_DELETE_REFUSED", "could not remove first file", err)
			}
			return CommitResult{}, err
		}
	}
	changed, err := git(append([]string{"status", "--porcelain", "--"}, files...)...)
	if err != nil {
		if len(toRemove) == 0 {
			return refuse("COMMIT_STATUS_UNVERIFIED", "Git status could not be read", err)
		}
		return CommitResult{}, err
	}
	if strings.TrimSpace(changed) == "" {
		if len(toRemove) == 0 {
			return refuse("COMMIT_NO_CHANGES", "none of the files has changes", nil)
		}
		return CommitResult{}, fmt.Errorf("files removed but Git has no changes for the listed paths")
	}
	// --only commits just these paths even if other paths are staged.
	var present, gone []string
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(root, f)); err == nil {
			present = append(present, f)
		} else {
			gone = append(gone, f)
		}
	}
	if len(present) > 0 {
		flags := []string{"add"}
		if expected != nil {
			flags = append(flags, "--intent-to-add")
		}
		if _, err = git(append(append(flags, "--"), present...)...); err != nil {
			return CommitResult{}, err
		}
	}
	if expected == nil && len(gone) > 0 {
		if _, err = git(append([]string{"rm", "-q", "--cached", "--ignore-unmatch", "--"}, gone...)...); err != nil {
			return CommitResult{}, err
		}
	}
	if _, err = git(append([]string{"-c", "core.hooksPath=" + hooks, "-c", "core.logAllRefUpdates=true", "commit", "-q", "--only", "-m", msg, "--"}, files...)...); err != nil {
		return CommitResult{}, err
	}
	head, _ := git("rev-parse", "HEAD")
	stat, _ := git("show", "--stat", "--format=", "HEAD")
	return CommitResult{Trust: trust.Untrusted, Root: root, Commit: strings.TrimSpace(head), Files: files, Stat: strings.TrimSpace(stat)}, nil
}
