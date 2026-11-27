package executor

import (
	"context"
	"errors"
	"os"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/failure"
)

type CandidateRetirement = candidateimage.CandidateRetirement

const CandidateDeploymentLock = candidateimage.CandidateDeploymentLock

// Fixed root-only maintenance boundary. No caller path or ownership claim is
// accepted; a fingerprint authorizes only this already-owned image.
func RetireCandidateImage(ctx context.Context, id, fingerprint string) (CandidateRetirement, error) {
	if os.Geteuid() != 0 || !idPattern.MatchString(id) {
		return CandidateRetirement{}, Hold(failure.PolicyDenied, "RETIRE_INPUT_INVALID", "candidate.RetireCandidateImage", "retirement requires root and candidate id", nil)
	}
	c, err := OpenAuthority()
	if err != nil {
		return CandidateRetirement{}, err
	}
	var result CandidateRetirement
	err = candidateimage.WithDeploymentLock(ctx, func() error {
		return candidateimage.WithStoreLock(ctx, CandidateArtifactRoot, 0, func() error {
			raw, err := c.db.GetContext(ctx, candidateimage.OwnershipKey(id))
			var born CandidateOwnership
			if err != nil || candidateimage.DecodeRecord(raw, &born) != nil {
				return Hold(failure.FencedUnknown, "CANDIDATE_RECORD_UNAVAILABLE", "candidate.RetireCandidateImage", "candidate ownership record unavailable", err)
			}
			invoke := func() error {
				var err error
				result, err = c.candidateStore(SystemdFence{}).RetireLocked(ctx, CandidateArtifactRoot, id, fingerprint, [2]string{"/usr/local/bin/mcpshka", "/usr/local/bin/mcpshka.previous"}, 0)
				return err
			}
			root, err := os.OpenRoot(CandidateArtifactRoot)
			if err != nil {
				return Hold(failure.EvidenceMissing, "CANDIDATE_STORE_UNAVAILABLE", "candidate.RetireCandidateImage", "candidate store unavailable", err)
			}
			_, pathErr := root.Lstat(id + ".candidate")
			root.Close()
			if errors.Is(pathErr, os.ErrNotExist) {
				return invoke()
			}
			return c.WithPermitLock(ctx, born.Owner.Pin, invoke)
		})
	})
	return result, err
}
