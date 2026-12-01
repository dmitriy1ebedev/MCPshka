package cardproof

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"

	"mcpshka/internal/cardlane/candidate"
	"mcpshka/internal/failure"
	"mcpshka/internal/repopath"
	"mcpshka/internal/statestore"
)

type Stores struct {
	Root    string
	ValidID func(string) bool
	Open    func(context.Context, string) (repopath.DirectoryIdentity, error)
	Git     func(context.Context, repopath.DirectoryIdentity) cardcandidate.GitRead
}

func (s Stores) Resolve(ctx context.Context, base string) (string, error) {
	entries, err := os.ReadDir(s.Root)
	if err != nil {
		return "", err
	}
	store := ""
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".git")
		if !ok || !entry.IsDir() || !s.ValidID(id) {
			continue
		}
		repo, err := s.Open(ctx, id)
		if err != nil {
			continue
		}
		head, err := s.Git(ctx, repo)("rev-parse", "--verify", "refs/heads/main")
		if err != nil || strings.TrimSpace(string(head)) != base {
			continue
		}
		if store != "" {
			return "", errors.New("more than one protected store matches the pinned card base: HOLD")
		}
		store = id
	}
	if store == "" {
		return "", errors.New("no protected store matches the pinned card base: HOLD")
	}
	return store, nil
}

type Proof struct {
	Store        string
	Repository   repopath.DirectoryIdentity
	Commit, Tree string
	Candidate    cardcandidate.Candidate
}

func proofKey(permit string) string { return "card-release-proof/" + permit }

func (s Stores) Record(ctx context.Context, db *statestore.DB, permit string, proof Proof) error {
	key := proofKey(permit)
	raw, err := db.Get(key)
	if err == nil {
		var saved Proof
		if json.Unmarshal(raw, &saved) != nil || saved != proof {
			return failure.ErrHold
		}
		return nil
	}
	main, err := s.Git(ctx, proof.Repository)("rev-parse", "refs/heads/main")
	if err != nil || strings.TrimSpace(string(main)) != proof.Candidate.Base {
		return failure.ErrHold
	}
	raw, err = json.Marshal(proof)
	if err != nil {
		return err
	}
	inserted, err := db.PutIfAbsent(key, raw)
	if err != nil {
		return err
	}
	if !inserted {
		return failure.ErrHold
	}
	return nil
}

func (s Stores) Verify(ctx context.Context, db *statestore.DB, permit, commit, tree string) (Proof, error) {
	var proof Proof
	raw, err := db.Get(proofKey(permit))
	if err != nil || json.Unmarshal(raw, &proof) != nil || !s.ValidID(proof.Store) || proof.Commit != commit || proof.Tree != tree {
		return proof, failure.ErrHold
	}
	repo, err := s.Open(ctx, proof.Store)
	if err != nil || repo != proof.Repository {
		return proof, failure.ErrHold
	}
	return proof, verifyProtectedCandidate(s.Git(ctx, repo), proof)
}

func verifyProtectedCandidate(git cardcandidate.GitRead, proof Proof) error {
	main, err := git("rev-parse", "refs/heads/main")
	if err != nil || strings.TrimSpace(string(main)) != proof.Commit {
		return failure.ErrHold
	}
	candidate, err := cardcandidate.VerifyCandidate(git, proof.Candidate.Base, proof.Commit)
	if err != nil {
		return err
	}
	if candidate != proof.Candidate {
		return failure.ErrHold
	}
	return nil
}
