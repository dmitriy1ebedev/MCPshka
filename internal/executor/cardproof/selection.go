package cardproof

import (
	"context"
	"slices"
	"strings"

	"mcpshka/internal/cardlane/candidate"
	"mcpshka/internal/distributedci"
	"mcpshka/internal/failure"
)

func GatePackages(ctx context.Context, git cardcandidate.GitRead, repo, commit string) ([]string, bool, error) {
	c, err := cardcandidate.ReadCandidate(git, commit)
	if err != nil {
		return nil, false, nil
	}
	main, err := git("rev-parse", "refs/heads/main")
	if err != nil {
		return nil, true, err
	}
	if _, err := cardcandidate.VerifyCandidate(git, strings.TrimSpace(string(main)), commit); err != nil {
		return nil, true, err
	}
	pkgs, err := distributedci.CardAffected(ctx, repo, c.Code, c.Base)
	if err == nil && !slices.Contains(pkgs, "./internal/archlint") {
		err = failure.ErrHold
	}
	return pkgs, true, err
}
