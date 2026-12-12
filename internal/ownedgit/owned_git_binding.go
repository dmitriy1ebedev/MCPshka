package ownedgit

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"

	"mcpshka/internal/failure"
	"mcpshka/internal/integrationqueue"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/repopath"
)

func (s Store) ApprovalPins(ctx context.Context, r integrationqueue.Request, repo repopath.DirectoryIdentity, pin permitrecord.Pin, launch string) (OwnedGitBranch, error) {
	if s.DB == nil || !permitrecord.ValidID(r.OwnedBranchID) || !integrationqueue.ValidSourceBranch(r.Branch) || !commitPattern.MatchString(r.Commit) || !permitrecord.ValidPin(pin) || !permitrecord.ValidID(launch) {
		return OwnedGitBranch{}, failure.ErrHold
	}
	raw, err := s.DB.GetContext(ctx, ownedGitBranchKey(r.OwnedBranchID))
	var born OwnedGitBranch
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || len(raw) > 8192 || d.Decode(&born) != nil || d.Decode(new(any)) != io.EOF || born.Version != 1 || born.State != "READY" || born.ID != r.OwnedBranchID || born.Repository != repo || born.Ref != "refs/heads/"+r.Branch || born.Commit != r.Commit || born.Owner.Pin != pin || born.Owner.LaunchID != launch || born.Owner.PermitCommit != r.Commit || born.Device != repo.Device || born.Inode == 0 {
		return OwnedGitBranch{}, failure.ErrHold
	}
	// Check the sealed reservation as well; another resource may not borrow
	// this name even if it carries the same commit and execution trace.
	want := born
	want.State = "CREATE_INTENT"
	want.Device = 0
	want.Inode = 0
	reservation, _ := json.Marshal(want)
	prior, err := s.DB.GetContext(ctx, ownedGitBranchNameKey(repo.CommonDir, born.Ref))
	if err != nil || !bytes.Equal(prior, reservation) {
		return OwnedGitBranch{}, failure.ErrHold
	}
	return born, nil
}

func ownedBranchApprovalKey(id string) string {
	return "executor/owned-git-branch-approvals/" + id + ".json"
}

func (s Store) ReserveApproval(ctx context.Context, id, approval string) error {
	if s.DB == nil || !permitrecord.ValidID(id) || !digestPattern.MatchString(approval) {
		return failure.ErrHold
	}
	raw, _ := json.Marshal(struct {
		Version                int
		ResourceID, ApprovalID string
	}{1, id, approval})
	fresh, err := s.DB.PutIfAbsent(ownedBranchApprovalKey(id), raw)
	if err != nil {
		return err
	}
	if !fresh {
		return s.InspectApproval(ctx, id, approval)
	}
	return nil
}

func (s Store) InspectApproval(ctx context.Context, id, approval string) error {
	if s.DB == nil || !permitrecord.ValidID(id) || !digestPattern.MatchString(approval) {
		return failure.ErrHold
	}
	want, _ := json.Marshal(struct {
		Version                int
		ResourceID, ApprovalID string
	}{1, id, approval})
	raw, err := s.DB.GetContext(ctx, ownedBranchApprovalKey(id))
	if err != nil || !bytes.Equal(raw, want) {
		return failure.ErrHold
	}
	return nil
}

// ValidateBinding checks the live branch for root approval issuance.
func (s Store) ValidateBinding(ctx context.Context, r integrationqueue.Request, repo repopath.DirectoryIdentity, pin permitrecord.Pin, launch string) error {
	born, err := s.ApprovalPins(ctx, r, repo, pin, launch)
	if err != nil {
		return failure.ErrHold
	}
	if err := s.VerifyRepository(ctx, repo); err != nil {
		return failure.ErrHold
	}
	if err := s.VerifyOwner(ctx, born.Owner); err != nil {
		return failure.ErrHold
	}
	root, err := os.OpenRoot(repo.CommonDir)
	if err != nil {
		return failure.ErrHold
	}
	defer root.Close()
	return inspectOwnedGitBranch(root, born, born.Ref, s.UID)
}
