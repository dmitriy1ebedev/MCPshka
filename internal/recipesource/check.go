// Package recipesource attests the clean checkout from which the sealed
// constructor may read an immutable commit.
package recipesource

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/failure"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/repopath"
)

type gitOutput struct{ bytes.Buffer }

func (b *gitOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8192 {
		return 0, errors.New("Git evidence exceeded budget")
	}
	return b.Buffer.Write(p)
}

func Checkout(repo, worktree string, resolve func(string) (string, error), link func(string) string) (string, error) {
	if worktree == "" {
		return repo, nil
	}
	resolved, err := resolve(worktree)
	if !repopath.Shape(worktree, repo) || err != nil || resolved != worktree || link(worktree) != repo {
		return "", executor.Hold(failure.FencedUnknown, "RECIPE_WORKTREE_MISMATCH", "recipesource.Checkout", "linked recipe source is not in the pinned repository", err)
	}
	return worktree, nil
}

func Check(ctx context.Context, repo, worktree, commit string) (retErr error) {
	budget := time.Duration(0)
	if deadline, ok := ctx.Deadline(); ok {
		budget = time.Until(deadline)
	}
	defer func() {
		if retErr != nil && ctx.Err() != nil {
			retErr = failure.Context(ctx, "rootbroker.recipeSourceClean", budget, retErr)
		}
	}()
	if err := ctx.Err(); err != nil {
		return err
	}

	source, err := Checkout(repo, worktree, filepath.EvalSymlinks, repopath.Worktree)
	if err != nil {
		return err
	}
	if err := projectlease.ValidateGitStatusInputs(ctx, source); err != nil {
		return err
	}
	account, err := user.Lookup("mcpshka")
	if err != nil || account.Uid != "994" {
		return executor.Hold(failure.PolicyDenied, "RECIPE_ACCOUNT_INVALID", "rootbroker.recipeSourceClean", "recipe Git account unavailable or unexpected", err)
	}
	gid, err := strconv.ParseUint(account.Gid, 10, 32)
	if err != nil || gid == 0 || gid == uint64(^uint32(0)) {
		return executor.Hold(failure.PolicyDenied, "RECIPE_GROUP_INVALID", "rootbroker.recipeSourceClean", "recipe Git group invalid", err)
	}
	git := func(args ...string) (string, error) {
		fixed := []string{"--no-replace-objects", "--no-lazy-fetch", "-c", "safe.directory=" + source, "-c", "protocol.allow=never", "-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-C", source}
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append(fixed, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0"}
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 994, Gid: uint32(gid), NoSetGroups: false}}
		out := &gitOutput{}
		cmd.Stdout = out
		if err := cmd.Run(); err != nil || out.Len() > 8192 {
			return "", executor.Hold(failure.FailedVerified, "RECIPE_GIT_FAILED", "rootbroker.recipeSourceClean.git", "recipe Git read failed or exceeded output limit", err)
		}
		return string(out.Bytes()), nil
	}
	root, err := git("rev-parse", "--show-toplevel")
	if err != nil || strings.TrimSpace(root) != source {
		return executor.Hold(failure.FencedUnknown, "RECIPE_ROOT_MISMATCH", "rootbroker.recipeSourceClean", "recipe repository root unverified", err)
	}
	common, err := git("rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || strings.TrimSpace(common) != filepath.Join(repo, ".git") {
		return executor.Hold(failure.FencedUnknown, "RECIPE_OBJECT_STORE_MISMATCH", "recipesource.Check", "recipe source is outside the pinned object store", err)
	}
	head, err := git("rev-parse", "--verify", "HEAD")
	if err != nil || strings.TrimSpace(head) != commit {
		return executor.Hold(failure.FencedUnknown, "RECIPE_HEAD_MISMATCH", "rootbroker.recipeSourceClean", "recipe commit changed or unverified", err)
	}
	dirty, err := git("status", "--porcelain=v1", "--untracked-files=no", "--ignore-submodules=all")
	if err != nil || dirty != "" {
		return executor.Hold(failure.FencedUnknown, "RECIPE_SOURCE_DIRTY", "rootbroker.recipeSourceClean", "recipe source is dirty or unverified", err)
	}
	return nil
}
