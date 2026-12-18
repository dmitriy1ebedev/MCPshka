package executor

import (
	"context"

	"mcpshka/internal/candidateimage"
)

type CandidateRetirement = candidateimage.CandidateRetirement

const CandidateDeploymentLock = candidateimage.CandidateDeploymentLock

func RetireCandidateImage(ctx context.Context, id, fingerprint string) (CandidateRetirement, error) {
	return candidateOperations().RetireCandidateImage(ctx, id, fingerprint)
}
