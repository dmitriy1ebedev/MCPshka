package executor

import (
	"context"

	"mcpshka/internal/candidateimage"
)

const CandidateSourceRoot = candidateimage.SourceRoot

type CandidateCopyApproval = candidateimage.CandidateCopyApproval

func ApproveCandidateCopy(ctx context.Context, permit, approval, candidate, name, hash string) (CandidateCopyApproval, error) {
	return candidateOperations().ApproveCandidateCopy(ctx, permit, approval, candidate, name, hash)
}

func PublishApprovedCandidate(ctx context.Context, id string) (CandidateOwnership, error) {
	return candidateOperations().PublishApprovedCandidate(ctx, id)
}
