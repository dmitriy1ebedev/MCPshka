package executor

import (
	"context"
	"os"

	"mcpshka/internal/candidateimage"
)

const CandidateSourceRoot = "/root/repos/mcpshka/bin"

type CandidateCopyApproval = candidateimage.CandidateCopyApproval

// Operator-only preparation does not execute candidate bytes. A supervisor
// copy approval is neither a build attestation nor permission to deploy.
func ApproveCandidateCopy(ctx context.Context, permit, approval, candidate, name, hash string) (CandidateCopyApproval, error) {
	if os.Geteuid() != 0 {
		return CandidateCopyApproval{}, ErrHold
	}
	c, m, err := OpenPermit(permit)
	if err != nil || m.Purpose != "project-test-v1" || !validSource(m.Source) || m.Source.Repo != "/root/repos/mcpshka" {
		return CandidateCopyApproval{}, ErrHold
	}
	s, err := c.Inspect(ctx, m.Pin)
	if err != nil || s.Result == nil {
		return CandidateCopyApproval{}, ErrHold
	}
	owner := CandidateOwner{Pin: m.Pin, LaunchID: s.Result.LaunchID, PermitCommit: m.Source.Commit}
	var result CandidateCopyApproval
	err = c.WithPermitLock(ctx, m.Pin, func() error {
		var err error
		result, err = c.candidateStore(SystemdFence{}).ApproveCopy(ctx, CandidateSourceRoot, approval, candidate, name, hash, owner)
		return err
	})
	if err != nil {
		return result, err
	}
	// Operator staging happens outside ProtectHome. The broker can then expose
	// the sealed private copy without any access to the legacy source tree.
	p, source, err := c.candidateStore(nil).OpenApproved(ctx, approval, CandidateSourceRoot)
	if err != nil {
		return result, err
	}
	defer source.Close()
	_, err = PublishCandidateImage(ctx, p.CandidateID, p.Owner.Pin, source, p.SHA256)
	return result, err
}

// Only an existing root-sealed approval is accepted by the daemon-facing API.
func PublishApprovedCandidate(ctx context.Context, id string) (CandidateOwnership, error) {
	if os.Geteuid() != 0 || !idPattern.MatchString(id) {
		return CandidateOwnership{}, ErrHold
	}
	c, err := OpenAuthority()
	if err != nil {
		return CandidateOwnership{}, err
	}
	raw, err := c.db.GetContext(ctx, candidateimage.ApprovalKey(id))
	var approval CandidateCopyApproval
	if err != nil || candidateimage.DecodeRecord(raw, &approval) != nil || approval.ID != id || approval.Version != 1 || approval.Parent.CommonDir != CandidateSourceRoot || !idPattern.MatchString(approval.CandidateID) {
		return CandidateOwnership{}, ErrHold
	}
	_, m, err := OpenPermit(approval.Owner.Pin.PermitID)
	if err != nil || m.Pin != approval.Owner.Pin || !validSource(m.Source) || m.Source.Commit != approval.Owner.PermitCommit || m.Source.Repo != "/root/repos/mcpshka" {
		return CandidateOwnership{}, ErrHold
	}
	if err := c.candidateOwnerStopped(ctx, approval.Owner, SystemdFence{}); err != nil {
		return CandidateOwnership{}, err
	}
	if prior, err := c.db.GetContext(ctx, candidateimage.OwnershipKey(approval.CandidateID)); err == nil {
		var born CandidateOwnership
		if candidateimage.DecodeRecord(prior, &born) != nil || born.Owner != approval.Owner || born.SHA256 != approval.SHA256 {
			return CandidateOwnership{}, ErrHold
		}
		if born.State == "READY" {
			return PublishCandidateImage(ctx, approval.CandidateID, approval.Owner.Pin, nil, approval.SHA256)
		}
	} else if !os.IsNotExist(err) {
		return CandidateOwnership{}, err
	}
	return CandidateOwnership{}, ErrHold
}
