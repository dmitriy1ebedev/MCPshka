package gitcontrol

import (
	"context"

	"mcpshka/internal/effectreconcile"
	"mcpshka/internal/gitprovider"
	"mcpshka/internal/idempotency"
)

func releaseInput(in ChangeInput) gitprovider.ReleaseInput {
	return gitprovider.ReleaseInput{Tag: in.Tag, Commit: in.Commit, Title: in.ReleaseTitle, Notes: in.ReleaseNotes}
}

func changeRelease(ctx context.Context, c *gitprovider.Client, in ChangeInput, db *idempotency.Store, key, owner string) (ChangeResult, error) {
	release := releaseInput(in)
	target := effectreconcile.Target{
		Kind: "provider-release", Action: in.Action, Provider: in.Provider, Namespace: in.Owner, Name: in.Repo,
		Tag: release.Tag, Commit: release.Commit, ContentHash: gitprovider.ReleaseContentHash(release.Title, release.Notes),
	}
	return effectreconcile.Run(ctx, db, key, "git_provider_change", in.IdempotencyKey, owner, in, func() (effectreconcile.Target, string, error) {
		before, err := c.CheckRelease(ctx, in.Owner, in.Repo, release)
		return target, before.State, err
	}, effectreconcile.ReleaseProbe(c.Release), func() (ChangeResult, error) {
		out, err := c.PublishRelease(ctx, in.Owner, in.Repo, release)
		return ChangeResult{Action: in.Action, Provider: in.Provider, State: out.State, Result: out}, err
	})
}
