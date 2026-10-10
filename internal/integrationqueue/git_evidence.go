package integrationqueue

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

// ObserveGitEvidence reads Git facts without mutating the target worktree.
// Callers must hold a valid integration lease when using these facts to
// transition persistent queue state.
func ObserveGitEvidence(ctx context.Context, repo, targetRef, candidate string) (RecoveryEvidence, error) {
	if !safeTargetBranch(targetRef) || !hexCommit.MatchString(candidate) {
		return RecoveryEvidence{}, errors.New("invalid Git evidence request")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	git := func(args ...string) (string, error) {
		all := append([]string{"-C", repo}, args...)
		cmd := exec.CommandContext(ctx, "git", all...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0"}
		output, err := cmd.Output()
		return strings.TrimSpace(string(output)), err
	}
	// Symbolic ref names are validated but must also be unambiguously
	// resolved under refs/heads; remote refs are not trusted as targets.
	head, err := git("rev-parse", "--verify", "refs/heads/"+targetRef+"^{commit}")
	if err != nil || !hexCommit.MatchString(head) {
		return RecoveryEvidence{}, errors.New("target ref unavailable")
	}
	evidence := RecoveryEvidence{TargetHead: head}
	if _, err = git("cat-file", "-e", candidate+"^{commit}"); err != nil {
		return evidence, nil
	}
	evidence.CandidateReachable = true
	// Only compare commit ancestry; no checkout, merge or reset is performed.
	if _, err = git("merge-base", "--is-ancestor", candidate, head); err == nil {
		evidence.CandidateMerged = true
	}
	// This checks the target worktree supplied by the caller, not every
	// linked worktree. A dirty integration worktree blocks reconciliation.
	status, err := git("status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return evidence, err
	}
	evidence.CleanTarget = status == ""
	return evidence, nil
}
