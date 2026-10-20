package integrationqueue

import (
	"context"
	"errors"
)

// PublishFastForward moves the working checkout of the target branch to a
// candidate that root already recorded as integrated. It only fast-forwards
// from the admitted target head; a moved, dirty or diverged checkout is HOLD.
// Repeating it after success reports ALREADY_PUBLISHED without Git effects.
func PublishFastForward(ctx context.Context, repo, targetBranch, targetHead, candidate string) (string, error) {
	if !safeBranch(targetBranch) && targetBranch != "main" && targetBranch != "master" {
		return "", errors.New("invalid target branch")
	}
	if !hexCommit.MatchString(targetHead) || !hexCommit.MatchString(candidate) || targetHead == candidate {
		return "", errors.New("invalid publication identities")
	}
	if root, err := readGit(ctx, repo, "rev-parse", "--show-toplevel"); err != nil || root != repo {
		return "", errors.New("publication requires the exact checkout root: HOLD")
	}
	ref := "refs/heads/" + targetBranch
	if head, err := readGit(ctx, repo, "symbolic-ref", "-q", "HEAD"); err != nil || head != ref {
		return "", errors.New("checkout is not on the integration target: HOLD")
	}
	head, err := directTargetHead(ctx, repo, ref)
	if err != nil {
		return "", err
	}
	if head == candidate {
		return "ALREADY_PUBLISHED", nil
	}
	if head != targetHead {
		return "", errors.New("target moved since admission: HOLD")
	}
	if ok, err := isAncestor(ctx, repo, targetHead, candidate); err != nil || !ok {
		return "", errors.New("candidate is not a fast-forward of the target: HOLD")
	}
	// Untracked local documents (ROADMAP, checkpoints) stay; tracked edits block.
	if dirty, err := readGit(ctx, repo, "status", "--porcelain=v1", "--untracked-files=no", "--ignore-submodules=all"); err != nil || dirty != "" {
		return "", errors.New("target checkout has tracked changes: HOLD")
	}
	if _, err := readGit(ctx, repo, "merge", "--ff-only", "--no-edit", candidate); err != nil {
		return "", errors.New("fast-forward outcome UNKNOWN; inspect checkout before retry")
	}
	if head, err := directTargetHead(ctx, repo, ref); err != nil || head != candidate {
		return "", errors.New("fast-forward outcome UNKNOWN; inspect checkout before retry")
	}
	return "PUBLISHED", nil
}
