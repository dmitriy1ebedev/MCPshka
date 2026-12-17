package cardcandidate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"mcpshka/internal/cardflag"
	"mcpshka/internal/versionbump"
)

// CommitBump writes a new branch using a private index. The submitted branch
// and its worktree remain available to the card author.
func CommitBump(ctx context.Context, repo, branch, card, base, code, version string) (string, error) {
	if !cardflag.Valid(card) || !strings.HasPrefix(branch, "card-release/") {
		return "", errors.New("invalid card release branch")
	}
	return withIndex(ctx, repo, func(run gitInput) (string, error) {
		git := func(args ...string) ([]byte, error) { return run(nil, args...) }
		ref := "refs/heads/" + branch
		if _, err := git("check-ref-format", ref); err != nil {
			return "", err
		}
		main, err := git("rev-parse", "--verify", "refs/heads/main")
		if err != nil || strings.TrimSpace(string(main)) != base {
			return "", errors.New("main changed during card tests: prepare a new candidate")
		}
		if existing, e := git("rev-parse", "--verify", ref); e == nil {
			head := strings.TrimSpace(string(existing))
			candidate, e := VerifyCandidate(git, base, head)
			if e != nil || candidate.Card != card || candidate.Code != code || candidate.Version != version {
				return "", errors.New("card release branch already holds a different candidate")
			}
			return head, nil
		}
		if err := CheckDiff(git, base, code); err != nil {
			return "", err
		}
		next, edits, err := BumpPlan(git, code)
		if err != nil {
			return "", err
		}
		if next != version {
			return "", errors.New("card version changed")
		}
		if _, err := git("read-tree", code); err != nil {
			return "", err
		}
		if err := writeEdits(run, edits); err != nil {
			return "", err
		}
		tree, err := git("write-tree")
		if err != nil {
			return "", err
		}
		commit, err := git("commit-tree", strings.TrimSpace(string(tree)), "-p", code, "-m", BumpMessage(card, base))
		if err != nil {
			return "", err
		}
		head := strings.TrimSpace(string(commit))
		if _, err = VerifyCandidate(git, base, head); err != nil {
			return "", err
		}
		if _, err = git("update-ref", ref, head, strings.Repeat("0", 40)); err != nil {
			return "", err
		}
		return head, nil
	})
}

type gitInput func([]byte, ...string) ([]byte, error)

func withIndex(ctx context.Context, repo string, apply func(gitInput) (string, error)) (string, error) {
	dir, err := os.MkdirTemp("", "mcpshka-release-index-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	run := func(stdin []byte, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"--no-replace-objects", "-C", repo}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_INDEX_FILE=" + filepath.Join(dir, "index"), "GIT_AUTHOR_NAME=MCPshka", "GIT_AUTHOR_EMAIL=mcpshka@localhost", "GIT_COMMITTER_NAME=MCPshka", "GIT_COMMITTER_EMAIL=mcpshka@localhost"}
		cmd.Stdin = bytes.NewReader(stdin)
		return cmd.Output()
	}
	return apply(run)
}

func writeEdits(run gitInput, edits []versionbump.Edit) error {
	for _, edit := range edits {
		blob, err := run(edit.After, "hash-object", "-w", "--stdin")
		if err != nil {
			return err
		}
		if _, err := run(nil, "update-index", "--cacheinfo", "100644,"+strings.TrimSpace(string(blob))+","+edit.Path); err != nil {
			return err
		}
	}
	return nil
}
