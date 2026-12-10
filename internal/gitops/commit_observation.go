package gitops

import (
	"context"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpshka/internal/trust"
)

var observCommitSHA = regexp.MustCompile("^[0-9a-f]{40}$")
var observCommitMarker = regexp.MustCompile("^mcpshka-[0-9a-f]{32}$")

// CommitHEAD pins the source from which a later commit must be observed.
func CommitHEAD(root string) (string, error) {
	out, _, _, truncated, err := runBounded(root, 3*time.Second, 8192, "git", "--no-replace-objects", "rev-parse", "--verify", "HEAD")
	if err != nil || truncated {
		return "", errors.New("commit HEAD unverified")
	}
	head := strings.TrimSpace(string(out))
	if !observCommitSHA.MatchString(head) {
		return "", errors.New("commit HEAD is not an exact SHA")
	}
	return head, nil
}

// ObserveCommit reads the Git reflog entry written by the exact tracked commit.
// A new HEAD alone cannot attribute a commit to a lost request.
func ObserveCommit(ctx context.Context, root, marker, before string) (CommitResult, bool, error) {
	if !filepath.IsAbs(root) || !observCommitMarker.MatchString(marker) || ctx.Err() != nil {
		return CommitResult{}, false, errors.New("commit observation is unpinned")
	}
	raw, _, _, truncated, err := runBounded(root, 3*time.Second, 64<<10, "git", "--no-replace-objects", "reflog", "-n", "64", "--format=%H%x00%gs", "HEAD")
	if err != nil || truncated {
		return CommitResult{}, false, errors.New("Git reflog unavailable")
	}
	for _, line := range strings.Split(string(raw), "\n") {
		sha, action, ok := strings.Cut(line, "\x00")
		if !ok || !strings.HasPrefix(action, marker+": ") || !observCommitSHA.MatchString(sha) {
			continue
		}
		stat, _, _, truncated, err := runBounded(root, 3*time.Second, 64<<10, "git", "--no-replace-objects", "diff-tree", "--root", "--no-commit-id", "--name-only", "-r", "-z", sha)
		if err != nil || truncated {
			return CommitResult{}, false, errors.New("observed commit file evidence unavailable")
		}
		files := strings.Split(strings.TrimSuffix(string(stat), "\x00"), "\x00")
		return CommitResult{Trust: trust.Untrusted, Root: root, Commit: sha, Files: files}, false, nil
	}
	head, err := CommitHEAD(root)
	return CommitResult{}, err == nil && before != "" && head == before, err
}

func (s *Service) CommitTracked(path string, files, deletes []string, message string, expected map[string]string, marker string) (CommitResult, error) {
	if !observCommitMarker.MatchString(marker) {
		return CommitResult{}, errors.New("invalid reflog observation marker")
	}
	return s.commitChanges(path, files, deletes, message, expected, marker)
}
