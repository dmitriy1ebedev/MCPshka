package candidateimage

import (
	"context"
	"os"
	"regexp"

	"mcpshka/internal/failure"
	"mcpshka/internal/statestore"
)

var commitPattern = regexp.MustCompile("^[0-9a-f]{40}$")
var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

// Store persists candidate ownership, copy approvals and retirement receipts.
type Store struct {
	db          *statestore.DB
	verifyOwner func(context.Context, CandidateOwner) error
	checkSpace  func(*os.Root, uint64) error
}

func NewStore(db *statestore.DB, verifyOwner func(context.Context, CandidateOwner) error, checkSpace func(*os.Root, uint64) error) Store {
	return Store{db: db, verifyOwner: verifyOwner, checkSpace: checkSpace}
}

func (s Store) checkOwner(ctx context.Context, owner CandidateOwner) error {
	if s.verifyOwner == nil {
		return failure.ErrHold
	}
	return s.verifyOwner(ctx, owner)
}
