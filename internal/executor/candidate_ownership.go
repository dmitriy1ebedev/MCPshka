package executor

import (
	"context"
	"os"

	"mcpshka/internal/candidateimage"
)

const CandidateArtifactRoot = AuthorityRoot + "/candidates"

type CandidateOwner = candidateimage.CandidateOwner
type CandidateOwnership = candidateimage.CandidateOwnership

func (c *Controller) candidateStore(observer stoppedObserver) candidateimage.Store {
	return candidateimage.NewStore(c.db, func(ctx context.Context, owner CandidateOwner) error {
		return c.candidateOwnerStopped(ctx, owner, observer)
	}, protectedImportSpace)
}

func (c *Controller) candidateOwnerStopped(ctx context.Context, owner CandidateOwner, observer stoppedObserver) error {
	if !validPin(owner.Pin) || !idPattern.MatchString(owner.LaunchID) || !commitPattern.MatchString(owner.PermitCommit) || observer == nil {
		return ErrHold
	}
	s, err := c.Inspect(ctx, owner.Pin)
	if err != nil || s.State != "FENCED" || len(s.Launches) != 1 || s.Result == nil || s.Result.State != "SUCCEEDED" || s.Result.LaunchID != owner.LaunchID {
		return ErrHold
	}
	l := s.Launches[0]
	if l.ID != owner.LaunchID || l.State != "FENCED" || l.Identity == nil || observer.VerifyStopped(ctx, l.ID, *l.Identity) != nil {
		return ErrHold
	}
	return nil
}

// PublishCandidateImage is a trusted supervisor boundary, not an MCP enrollment
// endpoint. This records a supervisor copy attributed to a permit, never build
// provenance or deployment authority. No legacy file is adopted.
func PublishCandidateImage(ctx context.Context, id string, pin Pin, source *os.File, digest string) (CandidateOwnership, error) {
	if os.Geteuid() != 0 {
		return CandidateOwnership{}, ErrHold
	}
	c, m, err := OpenPermit(pin.PermitID)
	if err != nil || m.Pin != pin || !validSource(m.Source) {
		return CandidateOwnership{}, ErrHold
	}
	s, err := c.Inspect(ctx, pin)
	if err != nil || s.Result == nil {
		return CandidateOwnership{}, ErrHold
	}
	owner := CandidateOwner{Pin: pin, LaunchID: s.Result.LaunchID, PermitCommit: m.Source.Commit}
	var born CandidateOwnership
	err = candidateimage.WithStoreLock(ctx, CandidateArtifactRoot, 0, func() error {
		return c.WithPermitLock(ctx, pin, func() error {
			var err error
			born, err = c.candidateStore(SystemdFence{}).PublishLocked(ctx, CandidateArtifactRoot, id, owner, source, digest, 0)
			return err
		})
	})
	return born, err
}
