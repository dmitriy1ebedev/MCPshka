package adminops

import (
	"context"
	"time"

	"mcpshka/internal/notify"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/statestore"
)

func ChallengeState(ctx context.Context, c notify.AdminChallenge) (string, error) {
	out, err := Run[rootbroker.AdminSessionView](ctx, "status", c.ID, c.Owner)
	return out.State, err
}

func WatchGrants(db *statestore.DB) func(context.Context, time.Time) error {
	return func(ctx context.Context, now time.Time) error {
		out, err := Run[rootbroker.AdminSessionView](ctx, "window")
		if err != nil {
			return err
		}
		return notify.ObserveCurrentGrant(ctx, db, out.ID, out.Owner, out.State, out.GrantExpiresAt, now)
	}
}
