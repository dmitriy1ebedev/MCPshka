package ownedgit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"mcpshka/internal/failure"
	"mcpshka/internal/gitobjects"
	"mcpshka/internal/integrationqueue"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/repopath"
)

// Approval carries the sealed integration pins needed for branch retirement.
type Approval struct {
	ID          string
	Request     integrationqueue.Request
	ExecutionID string
	Repository  repopath.DirectoryIdentity
	TestPin     permitrecord.Pin
	LaunchID    string
}

type GitBranchRetirement struct {
	Version     int    `json:"version"`
	ApprovalID  string `json:"approval_id"`
	ResourceID  string `json:"resource_id"`
	ExecutionID string `json:"execution_id"`
	Generation  uint64 `json:"generation"`
	BirthSHA256 string `json:"birth_sha256"`
	RecoveryID  string `json:"recovery_id"`
	State       string `json:"state"`
}

func gitBranchRetirementKey(id string) string {
	return "executor/git-branch-retirements/" + id + ".json"
}

// Retire requires fresh supervisor proof, never a caller Boolean. Root
// locks remain held across fresh proof, filesystem checks and unlink.
func (s Store) Retire(ctx context.Context, a Approval, generation uint64, proof func() error, afterDelete func() error) (GitBranchRetirement, error) {
	if ctx.Err() != nil {
		return GitBranchRetirement{}, ctx.Err()
	}
	if generation == 0 || proof == nil || !digestPattern.MatchString(a.ID) || !permitrecord.ValidID(a.ExecutionID) {
		return GitBranchRetirement{}, failure.ErrHold
	}
	if err := s.InspectApproval(ctx, a.Request.OwnedBranchID, a.ID); err != nil {
		return GitBranchRetirement{}, failure.ErrHold
	}
	born, err := s.ApprovalPins(ctx, a.Request, a.Repository, a.TestPin, a.LaunchID)
	if err != nil {
		return GitBranchRetirement{}, failure.ErrHold
	}
	if err := s.VerifyRepository(ctx, born.Repository); err != nil {
		return GitBranchRetirement{}, failure.ErrHold
	}
	root, err := os.OpenRoot(born.Repository.CommonDir)
	if err != nil {
		return GitBranchRetirement{}, failure.ErrHold
	}
	defer root.Close()
	encoded, _ := json.Marshal(born)
	digest := sha256.Sum256(encoded)
	recoverySum := sha256.Sum256([]byte("owned-git-recovery:" + born.ID))
	want := GitBranchRetirement{Version: 1, ApprovalID: a.ID, ResourceID: born.ID, ExecutionID: a.ExecutionID, Generation: generation, BirthSHA256: hex.EncodeToString(digest[:]), RecoveryID: hex.EncodeToString(recoverySum[:16]), State: "DELETE_INTENT"}
	receipt := want
	raw, readErr := s.DB.GetContext(ctx, gitBranchRetirementKey(a.ID))
	if readErr == nil {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if len(raw) > 8192 || d.Decode(&receipt) != nil || d.Decode(new(any)) != io.EOF {
			return receipt, failure.ErrHold
		}
		pins := receipt
		pins.State = want.State
		if pins != want || (receipt.State != "DELETE_INTENT" && receipt.State != "DELETED") {
			return receipt, failure.ErrHold
		}
	} else if !os.IsNotExist(readErr) {
		return receipt, readErr
	}
	if readErr == nil {
		if _, err := root.Lstat(born.Ref); os.IsNotExist(err) {
			if err := s.verifyOwnedBranchRecovery(ctx, root, born, receipt.RecoveryID); err != nil {
				return receipt, err
			}
			if receipt.State == "DELETED" {
				return receipt, nil
			}
			if err := s.SyncRef(root, born.Ref); err != nil {
				return receipt, failure.ErrHold
			}
			return s.finishOwnedBranchRetirement(receipt, raw)
		} else if err != nil || receipt.State == "DELETED" {
			return receipt, failure.ErrHold
		}
	}
	if err := proof(); err != nil {
		return receipt, failure.ErrHold
	}
	if err := inspectOwnedGitBranch(root, born, born.Ref, s.UID); err != nil {
		return receipt, err
	}
	// Require current reachability as well as the sealed completion receipt.
	if err := s.VerifyIntegrated(ctx, root, "refs/heads/"+a.Request.TargetBranch, born.Commit); err != nil {
		return receipt, failure.ErrHold
	}
	recoveryRef := "refs/mcpshka/recovery/owned-branches/" + born.ID
	if _, err := s.prepareOwnedGitRef(ctx, receipt.RecoveryID, born.Repository, recoveryRef, born.Owner, nil); err != nil {
		return receipt, err
	}
	if err := s.verifyOwnedBranchRecovery(ctx, root, born, receipt.RecoveryID); err != nil {
		return receipt, err
	}
	if os.IsNotExist(readErr) {
		raw, _ = json.Marshal(want)
		fresh, err := s.DB.PutIfAbsent(gitBranchRetirementKey(a.ID), raw)
		if err != nil || !fresh {
			return receipt, failure.ErrHold
		}
	}
	if err := proof(); err != nil {
		return receipt, failure.ErrHold
	}
	if err := inspectOwnedGitBranch(root, born, born.Ref, s.UID); err != nil {
		return receipt, err
	}
	if err := root.Remove(born.Ref); err != nil {
		return receipt, failure.ErrHold
	}
	if err := s.SyncRef(root, born.Ref); err != nil {
		return receipt, failure.ErrHold
	}
	if afterDelete != nil {
		if err := afterDelete(); err != nil {
			return receipt, err
		}
	}
	return s.finishOwnedBranchRetirement(receipt, raw)
}

func (s Store) finishOwnedBranchRetirement(receipt GitBranchRetirement, raw []byte) (GitBranchRetirement, error) {
	receipt.State = "DELETED"
	next, _ := json.Marshal(receipt)
	ok, err := s.DB.Replace(gitBranchRetirementKey(receipt.ApprovalID), raw, next)
	if err != nil || !ok {
		return receipt, failure.ErrHold
	}
	return receipt, nil
}

func (s Store) verifyOwnedBranchRecovery(ctx context.Context, root *os.Root, source OwnedGitBranch, recoveryID string) error {
	raw, err := s.DB.GetContext(ctx, ownedGitBranchKey(recoveryID))
	var recovery OwnedGitBranch
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err != nil || len(raw) > 8192 || d.Decode(&recovery) != nil || d.Decode(new(any)) != io.EOF || recovery.Version != 1 || recovery.State != "READY" || recovery.ID != recoveryID || recovery.Repository != source.Repository || recovery.Ref != "refs/mcpshka/recovery/owned-branches/"+source.ID || recovery.Commit != source.Commit || recovery.Owner != source.Owner || recovery.Device != source.Device || recovery.Inode == 0 {
		return failure.ErrHold
	}
	if err := inspectOwnedGitBranch(root, recovery, recovery.Ref, s.UID); err != nil {
		return err
	}
	return gitobjects.Validate(ctx, root, recovery.Commit)
}
