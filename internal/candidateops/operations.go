// Package candidateops coordinates candidate images with executor permit evidence.
package candidateops

import (
	"context"
	"os"
	"regexp"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
)

const sourceRepo = "/root/repos/mcpshka"

var commitPattern = regexp.MustCompile("^[0-9a-f]{40}$")

type Permit struct {
	Pin     permitrecord.Pin
	Purpose string
	Source  *permitrecord.SourceSnapshot
}

type Authority struct {
	Images         candidateimage.Store
	Inspect        func(context.Context, permitrecord.Pin) (permitrecord.Snapshot, error)
	VerifyOwner    func(context.Context, candidateimage.CandidateOwner) error
	WithPermitLock candidateimage.PermitLock
}

type Store struct {
	OpenAuthority func() (Authority, error)
	OpenPermit    func(string) (Authority, Permit, error)
	ValidSource   func(*permitrecord.SourceSnapshot) bool
}

type StoppedObserver interface {
	VerifyStopped(context.Context, string, permitrecord.Identity) error
}

func VerifyOwnerStopped(ctx context.Context, owner candidateimage.CandidateOwner, inspect func(context.Context, permitrecord.Pin) (permitrecord.Snapshot, error), observer StoppedObserver) error {
	if !permitrecord.ValidPin(owner.Pin) || !permitrecord.ValidID(owner.LaunchID) || !commitPattern.MatchString(owner.PermitCommit) || observer == nil {
		return failure.ErrHold
	}
	s, err := inspect(ctx, owner.Pin)
	if err != nil || s.State != "FENCED" || len(s.Launches) != 1 || s.Result == nil || s.Result.State != "SUCCEEDED" || s.Result.LaunchID != owner.LaunchID {
		return failure.ErrHold
	}
	l := s.Launches[0]
	if l.ID != owner.LaunchID || l.State != "FENCED" || l.Identity == nil || observer.VerifyStopped(ctx, l.ID, *l.Identity) != nil {
		return failure.ErrHold
	}
	return nil
}

// Operator-only preparation does not execute candidate bytes. A supervisor
// copy approval is neither a build attestation nor permission to deploy.
func (s Store) ApproveCandidateCopy(ctx context.Context, permit, approval, candidate, name, hash string) (candidateimage.CandidateCopyApproval, error) {
	if os.Geteuid() != 0 {
		return candidateimage.CandidateCopyApproval{}, failure.ErrHold
	}
	c, m, err := s.OpenPermit(permit)
	if err != nil || m.Purpose != "project-test-v1" || !s.ValidSource(m.Source) || m.Source.Repo != sourceRepo {
		return candidateimage.CandidateCopyApproval{}, failure.ErrHold
	}
	snapshot, err := c.Inspect(ctx, m.Pin)
	if err != nil || snapshot.Result == nil {
		return candidateimage.CandidateCopyApproval{}, failure.ErrHold
	}
	owner := candidateimage.CandidateOwner{Pin: m.Pin, LaunchID: snapshot.Result.LaunchID, PermitCommit: m.Source.Commit}
	var result candidateimage.CandidateCopyApproval
	err = c.WithPermitLock(ctx, m.Pin, func() error {
		var err error
		result, err = c.Images.ApproveCopy(ctx, candidateimage.SourceRoot, approval, candidate, name, hash, owner)
		return err
	})
	if err != nil {
		return result, err
	}
	// Operator staging happens outside ProtectHome. The broker can then expose
	// the sealed private copy without any access to the legacy source tree.
	p, source, err := c.Images.OpenApproved(ctx, approval, candidateimage.SourceRoot)
	if err != nil {
		return result, err
	}
	defer source.Close()
	_, err = s.PublishCandidateImage(ctx, p.CandidateID, p.Owner.Pin, source, p.SHA256)
	return result, err
}

// Only an existing root-sealed approval is accepted by the daemon-facing API.
func (s Store) PublishApprovedCandidate(ctx context.Context, id string) (candidateimage.CandidateOwnership, error) {
	if os.Geteuid() != 0 || !permitrecord.ValidID(id) {
		return candidateimage.CandidateOwnership{}, failure.ErrHold
	}
	c, err := s.OpenAuthority()
	if err != nil {
		return candidateimage.CandidateOwnership{}, err
	}
	store := c.Images
	approval, err := store.ReadApproval(ctx, id, candidateimage.SourceRoot)
	if err != nil {
		return candidateimage.CandidateOwnership{}, err
	}
	_, m, err := s.OpenPermit(approval.Owner.Pin.PermitID)
	if err != nil || m.Pin != approval.Owner.Pin || !s.ValidSource(m.Source) || m.Source.Commit != approval.Owner.PermitCommit || m.Source.Repo != sourceRepo {
		return candidateimage.CandidateOwnership{}, failure.ErrHold
	}
	if err := c.VerifyOwner(ctx, approval.Owner); err != nil {
		return candidateimage.CandidateOwnership{}, err
	}
	if err := store.RequireReady(ctx, approval); err != nil {
		return candidateimage.CandidateOwnership{}, err
	}
	return s.PublishCandidateImage(ctx, approval.CandidateID, approval.Owner.Pin, nil, approval.SHA256)
}

// PublishCandidateImage is a trusted supervisor boundary, not an MCP enrollment
// endpoint. This records a supervisor copy attributed to a permit, never build
// provenance or deployment authority. No legacy file is adopted.
func (s Store) PublishCandidateImage(ctx context.Context, id string, pin permitrecord.Pin, source *os.File, digest string) (candidateimage.CandidateOwnership, error) {
	if os.Geteuid() != 0 {
		return candidateimage.CandidateOwnership{}, failure.ErrHold
	}
	c, m, err := s.OpenPermit(pin.PermitID)
	if err != nil || m.Pin != pin || !s.ValidSource(m.Source) {
		return candidateimage.CandidateOwnership{}, failure.ErrHold
	}
	snapshot, err := c.Inspect(ctx, pin)
	if err != nil || snapshot.Result == nil {
		return candidateimage.CandidateOwnership{}, failure.ErrHold
	}
	owner := candidateimage.CandidateOwner{Pin: pin, LaunchID: snapshot.Result.LaunchID, PermitCommit: m.Source.Commit}
	return c.Images.Publish(ctx, candidateimage.ArtifactRoot, id, owner, source, digest, 0, c.WithPermitLock)
}

// Fixed root-only maintenance boundary. No caller path or ownership claim is
// accepted; a fingerprint authorizes only this already-owned image.
func (s Store) RetireCandidateImage(ctx context.Context, id, fingerprint string) (candidateimage.CandidateRetirement, error) {
	if os.Geteuid() != 0 || !permitrecord.ValidID(id) {
		return candidateimage.CandidateRetirement{}, failure.Hold(failure.PolicyDenied, "RETIRE_INPUT_INVALID", "candidate.RetireCandidateImage", "retirement requires root and candidate id", nil)
	}
	c, err := s.OpenAuthority()
	if err != nil {
		return candidateimage.CandidateRetirement{}, err
	}
	return c.Images.Retire(ctx, candidateimage.ArtifactRoot, id, fingerprint, [2]string{"/usr/local/bin/mcpshka", "/usr/local/bin/mcpshka.previous"}, 0, c.WithPermitLock)
}
