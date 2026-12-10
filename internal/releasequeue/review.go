package releasequeue

import (
	"context"

	"mcpshka/internal/diffreview"
	"mcpshka/internal/opencore"
)

// ReviewBranch is REV: the quick look at commit against main before the
// sealed test spends 40 minutes finding the same import mistake.
func ReviewBranch(ctx context.Context, commit string) ([]string, error) {
	return diffreview.Review(ctx, diffreview.Repo(Repo), "main", commit, opencore.ExcludedIn(Repo))
}
