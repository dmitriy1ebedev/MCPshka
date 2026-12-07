package adminops

import (
	"context"
	"strings"

	"mcpshka/internal/failure"
	"mcpshka/internal/rootbroker"
)

type SessionStatusReader func(ctx context.Context, session, owner string) (rootbroker.AdminSessionView, error)
type sessionStatusKey struct{}

// WithSessionStatusReader supplies the session authority from an in-process handler.
func WithSessionStatusReader(ctx context.Context, read SessionStatusReader) context.Context {
	return context.WithValue(ctx, sessionStatusKey{}, read)
}

func RequireActive(ctx context.Context, session string) error {
	return requireWindow(ctx, session, true)
}

func RequireLeaseWindow(ctx context.Context, session string) error {
	return requireWindow(ctx, session, false)
}

func requireWindow(ctx context.Context, session string, named bool) error {
	owner, err := Owner(ctx)
	if err != nil {
		return err
	}
	read, _ := ctx.Value(sessionStatusKey{}).(SessionStatusReader)
	if read == nil {
		read = func(ctx context.Context, session, owner string) (rootbroker.AdminSessionView, error) {
			return Run[rootbroker.AdminSessionView](ctx, "status", session, owner)
		}
	}
	session = strings.TrimSpace(session)
	view, readErr := read(ctx, session, owner)
	bound := readErr == nil && view.Owner == owner && (session == "" || view.ID == session)
	active := bound && view.State == "active"
	if active && (session != "" || !named) {
		return nil
	}
	e := failure.RejectedAs(failure.AuthRequired, "ADMIN_SESSION_REQUIRED", "adminops.requireWindow",
		"an active Face ID window for this owner is required", readErr)
	e.AuthWindow = &failure.AuthWindow{Scope: rootbroker.AdminSessionPolicy, State: "unverified"}
	if readErr == nil && (view.State == "blocked" || view.State == "not_found") {
		e.AuthWindow.State = view.State
	}
	if bound {
		e.AuthWindow.State = view.State
		e.AuthWindow.ExpiresAt = view.GrantExpiresAt
		if e.AuthWindow.ExpiresAt == nil {
			e.AuthWindow.ExpiresAt = view.ChallengeExpiresAt
		}
	}
	if active {
		e.Message = "admin_session_id required: reuse the current Face ID window"
		e.NextSafeAction.Arguments["session_id"] = view.ID
	} else if readErr == nil && view.State != "blocked" && view.State != "pending" {
		e.NextSafeAction.Tool = "admin_session_prepare"
	} else if bound && session != "" {
		e.NextSafeAction.Arguments["session_id"] = session
	}
	return e
}
