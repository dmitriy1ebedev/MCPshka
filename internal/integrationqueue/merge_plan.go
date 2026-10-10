package integrationqueue

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

type MergePlan struct {
	TargetHead    string
	Candidate     string
	FastForward   bool
	AlreadyMerged bool
	Diverged      bool
}

// PlanMerge is read-only and pins both refs to immutable commits.
// The caller must re-check TargetHead while holding the integration lock
// immediately before any actual mutation.
func PlanMerge(ctx context.Context, repo, targetBranch, candidate string) (MergePlan, error) {
	if !(safeBranch(targetBranch) || targetBranch == "main" || targetBranch == "master") || !hexCommit.MatchString(candidate) {
		return MergePlan{}, errors.New("invalid merge request")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0"}
		out, err := cmd.Output()
		return strings.TrimSpace(string(out)), err
	}
	head, err := run("rev-parse", "--verify", "refs/heads/"+targetBranch+"^{commit}")
	if err != nil || !hexCommit.MatchString(head) {
		return MergePlan{}, errors.New("target branch unavailable")
	}
	if _, err = run("cat-file", "-e", candidate+"^{commit}"); err != nil {
		return MergePlan{}, errors.New("candidate commit unavailable")
	}
	plan := MergePlan{TargetHead: head, Candidate: candidate}
	if _, err = run("merge-base", "--is-ancestor", candidate, head); err == nil {
		plan.AlreadyMerged = true
		return plan, nil
	}
	if _, err = run("merge-base", "--is-ancestor", head, candidate); err == nil {
		plan.FastForward = true
		return plan, nil
	}
	plan.Diverged = true
	return plan, nil
}
