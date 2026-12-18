package ownedgit

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mcpshka/internal/failure"
	"mcpshka/internal/integrationqueue"
)

func TestOwnedGitBranchApprovalBindsOwnerRepositoryRefAndCommit(t *testing.T) {
	c, repo, owner, probe := ownedGitBranchFixture(t)
	id := strings.Repeat("5", 32)
	ctx := context.Background()
	if _, err := c.PrepareBranch(ctx, id, repo, "task-r1", owner, nil); err != nil {
		t.Fatal(err)
	}
	r := integrationqueue.Request{OwnedBranchID: id, Branch: "task-r1", Commit: owner.PermitCommit}
	if err := c.ValidateBinding(ctx, r, repo, owner.Pin, owner.LaunchID); err != nil {
		t.Fatal(err)
	}
	for _, change := range []string{"resource", "branch", "commit", "repository", "owner", "launch", "fence"} {
		t.Run(change, func(t *testing.T) {
			bad, badRepo, pin, launch := r, repo, owner.Pin, owner.LaunchID
			probe.deny = false
			switch change {
			case "resource":
				bad.OwnedBranchID = strings.Repeat("6", 32)
			case "branch":
				bad.Branch = "other-task"
			case "commit":
				bad.Commit = strings.Repeat("7", 40)
			case "repository":
				badRepo.Inode++
			case "owner":
				pin.Generation++
			case "launch":
				launch = strings.Repeat("8", 32)
			case "fence":
				probe.deny = true
			}
			if err := c.ValidateBinding(ctx, bad, badRepo, pin, launch); !errors.Is(err, failure.ErrHold) {
				t.Fatal("foreign ownership accepted", err)
			}
		})
	}
	before := strings.Repeat("8", 64)
	if err := c.ReserveApproval(ctx, id, before); err != nil {
		t.Fatal(err)
	}
	if err := c.ReserveApproval(ctx, id, before); err != nil {
		t.Fatal("same approval replay denied", err)
	}
	if err := c.ReserveApproval(ctx, id, strings.Repeat("a", 64)); !errors.Is(err, failure.ErrHold) {
		t.Fatal("second task borrowed branch", err)
	}
}
