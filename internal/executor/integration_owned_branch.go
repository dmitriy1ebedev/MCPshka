package executor

import (
	"context"
	"mcpshka/internal/protectedgit"
	"os"
	"path/filepath"
	"time"

	"mcpshka/internal/integrationqueue"
	"mcpshka/internal/ownedgit"
)

func (c *Controller) ownedGit(observer stoppedObserver) ownedgit.Store {
	return ownedgit.Store{
		DB: c.db,
		VerifyRepository: func(ctx context.Context, repo RepositoryIdentity) error {
			_, err := c.protectedRepositoryBirth(ctx, ProtectedRepositoryRoot, repo, 0)
			return err
		},
		VerifyOwner: func(ctx context.Context, owner CandidateOwner) error {
			return c.candidateOwnerStopped(ctx, owner, observer)
		},
		VerifyIntegrated: func(ctx context.Context, root *os.Root, ref, commit string) error {
			head, err := readProtectedDirectRef(root, ref)
			if err != nil {
				return err
			}
			return protectedFastForward(ctx, root, commit, head)
		},
		SyncRef: syncProtectedRefDirectory,
	}
}

// PrepareOwnedGitBranch is an operator action for a requested development
// branch in an existing protected store. It creates no worktree and grants no
// execution, integration, deletion, or authority over legacy source branches.
func PrepareOwnedGitBranch(ctx context.Context, storeID, id, permitID, branch string) (ownedgit.OwnedGitBranch, error) {
	if os.Geteuid() != 0 || !idPattern.MatchString(storeID) || !idPattern.MatchString(id) || !integrationqueue.ValidSourceBranch(branch) {
		return ownedgit.OwnedGitBranch{}, ErrHold
	}
	c, m, err := OpenPermit(permitID)
	if err != nil || m.Purpose != "project-test-v1" || !validSource(m.Source) {
		return ownedgit.OwnedGitBranch{}, ErrHold
	}
	s, err := c.Inspect(ctx, m.Pin)
	if err != nil || s.Result == nil {
		return ownedgit.OwnedGitBranch{}, ErrHold
	}
	repo, err := protectedDirectoryIdentity(filepath.Join(ProtectedRepositoryRoot, storeID+".git"), 0)
	if err != nil {
		return ownedgit.OwnedGitBranch{}, ErrHold
	}
	owner := CandidateOwner{Pin: m.Pin, LaunchID: s.Result.LaunchID, PermitCommit: m.Source.Commit}
	var result ownedgit.OwnedGitBranch
	err = c.withIntegrationLock(ctx, repo, func() error {
		if err := protectedgit.VerifyStorage(ctx, repo.CommonDir, repo.Device, repo.Inode); err != nil {
			return err
		}
		return c.WithPermitLock(ctx, owner.Pin, func() error {
			var err error
			result, err = c.ownedGit(SystemdFence{}).PrepareBranch(ctx, id, repo, branch, owner, nil)
			return err
		})
	})
	return result, err
}

// RetireOwnedGitBranch is a root supervisor continuation of an already sealed
// successful integration. An approval without owned source proof stays HOLD.
func RetireOwnedGitBranch(ctx context.Context, id string) (ownedgit.GitBranchRetirement, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	a, err := IntegrationApprovalStatus(ctx, id)
	if err != nil {
		return ownedgit.GitBranchRetirement{}, ErrHold
	}
	c, err := OpenAuthority()
	if err != nil {
		return ownedgit.GitBranchRetirement{}, err
	}
	if a.Request.OwnedBranchID == "" {
		return ownedgit.GitBranchRetirement{Version: 1, ApprovalID: id, State: "HOLD"}, ErrHold
	}
	runtime, err := c.integrationRuntime(ctx, a)
	if err != nil || runtime.Claim.State != "RELEASED" || !runtime.Dispatched || runtime.Worker.State != "FENCED" || len(runtime.Worker.Launches) != 1 || runtime.Worker.Launches[0].Identity == nil || runtime.Worker.Pin.PermitID == a.TestPin.PermitID {
		return ownedgit.GitBranchRetirement{}, ErrHold
	}
	var result ownedgit.GitBranchRetirement
	// Integration dispatch takes worker permit before repository; source test
	// permits are distinct and are acquired last, never in the opposite order.
	err = c.WithPermitLock(ctx, runtime.Worker.Pin, func() error {
		return c.withIntegrationLock(ctx, a.Repository, func() error {
			return (liveIntegrationRecovery{controller: c}).WithWriterFence(ctx, a, func() error {
				return c.WithPermitLock(ctx, a.TestPin, func() error {
					proof := func() error {
						current, _, err := c.readIntegrationClaim(ctx, a.Repository.CommonDir)
						if err != nil || (current.State != "RELEASED" && current.State != "FAILED") || current.Generation < runtime.Claim.Generation {
							return ErrHold
						}
						fresh, err := c.integrationRuntime(ctx, a)
						if err != nil || !fresh.Dispatched || fresh.Claim != runtime.Claim || fresh.Launch != runtime.Launch || fresh.Worker.State != "FENCED" || len(fresh.Worker.Launches) != 1 || fresh.Worker.Launches[0].Identity == nil {
							return ErrHold
						}
						l := fresh.Worker.Launches[0]
						if l.State != "FENCED" || (SystemdFence{}).VerifyStopped(ctx, l.ID, *l.Identity) != nil {
							return ErrHold
						}
						return c.candidateOwnerStopped(ctx, CandidateOwner{Pin: a.TestPin, LaunchID: a.LaunchID, PermitCommit: a.Request.Commit}, SystemdFence{})
					}
					var err error
					approval := ownedgit.Approval{ID: a.ID, Request: a.Request, ExecutionID: a.ExecutionID, Repository: a.Repository, TestPin: a.TestPin, LaunchID: a.LaunchID}
					result, err = c.ownedGit(SystemdFence{}).Retire(ctx, approval, runtime.Claim.Generation, proof, nil)
					return err
				})
			})
		})
	})
	return result, err
}
