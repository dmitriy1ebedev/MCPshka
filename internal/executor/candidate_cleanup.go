package executor

import (
	"context"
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
	return c.candidateStore(SystemdFence{}).Retire(ctx, CandidateArtifactRoot, id, fingerprint, [2]string{"/usr/local/bin/mcpshka", "/usr/local/bin/mcpshka.previous"}, 0, c.WithPermitLock)
}
