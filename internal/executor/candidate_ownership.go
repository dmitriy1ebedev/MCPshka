package executor

import (
	"context"
	"os"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/candidateops"
)

const CandidateArtifactRoot = candidateimage.ArtifactRoot

type CandidateOwner = candidateimage.CandidateOwner
type CandidateOwnership = candidateimage.CandidateOwnership

func candidateOperations() candidateops.Store {
	return candidateops.Store{
		OpenAuthority: func() (candidateops.Authority, error) {
			c, err := OpenAuthority()
			if err != nil {
				return candidateops.Authority{}, err
			}
			return c.candidateAuthority(), nil
		},
		OpenPermit: func(id string) (candidateops.Authority, candidateops.Permit, error) {
			c, m, err := OpenPermit(id)
			if err != nil {
				return candidateops.Authority{}, candidateops.Permit{}, err
			}
			return c.candidateAuthority(), candidateops.Permit{Pin: m.Pin, Purpose: m.Purpose, Source: m.Source}, nil
		},
		ValidSource: validSource,
	}
}

func (c *Controller) candidateAuthority() candidateops.Authority {
	verifyOwner := func(ctx context.Context, owner CandidateOwner) error {
		return c.candidateOwnerStopped(ctx, owner, SystemdFence{})
	}
	return candidateops.Authority{
		Images:         candidateimage.NewStore(c.db, verifyOwner, protectedImportSpace),
		Inspect:        c.Inspect,
		VerifyOwner:    verifyOwner,
		WithPermitLock: c.WithPermitLock,
	}
}

func (c *Controller) candidateOwnerStopped(ctx context.Context, owner CandidateOwner, observer stoppedObserver) error {
	return candidateops.VerifyOwnerStopped(ctx, owner, c.Inspect, observer)
}

func PublishCandidateImage(ctx context.Context, id string, pin Pin, source *os.File, digest string) (CandidateOwnership, error) {
	return candidateOperations().PublishCandidateImage(ctx, id, pin, source, digest)
}
