// Package ownedgit records branch ownership and journals ref creation and retirement.
package ownedgit

import (
	"context"
	"os"
	"regexp"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/repopath"
	"mcpshka/internal/statestore"
)

var (
	commitPattern = regexp.MustCompile("^[0-9a-f]{40}$")
	digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
)

// Store uses the caller's repository, permit and ref checks at the point of use.
// Callers hold the supervisor locks required by each operation.
type Store struct {
	DB               *statestore.DB
	UID              uint32
	VerifyRepository func(context.Context, repopath.DirectoryIdentity) error
	VerifyOwner      func(context.Context, candidateimage.CandidateOwner) error
	VerifyIntegrated func(context.Context, *os.Root, string, string) error
	SyncRef          func(*os.Root, string) error
}
