package adminops

import (
	"context"

	"mcpshka/internal/adminsession"
	"mcpshka/internal/rootbroker"
)

type SessionStatusReader func(ctx context.Context, session, owner string) (string, error)

type sessionStatusKey struct{}

// WithSessionStatusReader supplies the session authority from an in-process handler.
func WithSessionStatusReader(ctx context.Context, read SessionStatusReader) context.Context {
	return context.WithValue(ctx, sessionStatusKey{}, read)
}

func RequireActive(ctx context.Context, session string) error {
	return adminsession.Require(ctx, session, Owner, sessionStatusReader(ctx))
}

func RequireLeaseWindow(ctx context.Context, session string) error {
	return adminsession.RequireWindow(ctx, session, Owner, sessionStatusReader(ctx))
}

func sessionStatusReader(ctx context.Context) SessionStatusReader {
	read, _ := ctx.Value(sessionStatusKey{}).(SessionStatusReader)
	if read == nil {
		read = func(ctx context.Context, session, owner string) (string, error) {
			v, err := Run[rootbroker.AdminSessionView](ctx, "status", session, owner)
			return v.State, err
		}
	}
	return read
}
