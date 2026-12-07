package adminops

import (
	"context"
	"errors"
	"testing"
	"time"

	"mcpshka/internal/rootbroker"

	"mcpshka/internal/authn"
	"mcpshka/internal/failure"
)

func TestOwnerRefusalLeadsToConnectedChat(t *testing.T) {
	for _, ctx := range []context.Context{context.Background(), authn.WithIdentity(context.Background(), authn.Identity{ID: "local-stdio"})} {
		_, err := Owner(ctx)
		var f *failure.Error
		if !errors.As(err, &f) || f.NextSafeAction.Tool != "admin_session_prepare" {
			t.Fatalf("refusal without a route: %v", err)
		}
	}
	if id, err := Owner(authn.WithIdentity(context.Background(), authn.Identity{ID: "openai-tunnel"})); err != nil || id != "openai-tunnel" {
		t.Fatal(id, err)
	}
}

func TestOwnerSharesWindowAcrossVerifiedClients(t *testing.T) {
	for _, id := range []authn.Identity{
		{ID: "openai-tunnel", Source: "registry"},
		{ID: "openai-tunnel", Source: "oauth", OAuthClientID: "claude"},
		{ID: "openai-tunnel", Source: "oauth", OAuthClientID: "codex"},
		{ID: "different-owner", Source: "oauth", OAuthClientID: "claude"},
	} {
		ctx := authn.WithIdentity(context.Background(), id)
		if owner, err := Owner(ctx); err != nil || owner != id.ID {
			t.Fatalf("client %q: owner=%q err=%v", id.OAuthClientID, owner, err)
		}
		if id.Source == "oauth" && authn.Principal(ctx) == id.ID {
			t.Fatal("client-bound principal lost")
		}
	}
}

func TestWindowRefusalCarriesVerifiedScopeAndExpiry(t *testing.T) {
	expiry := time.Now().Add(-time.Hour)
	ctx := authn.WithIdentity(t.Context(), authn.Identity{ID: "owner"})
	view := rootbroker.AdminSessionView{
		AdminSession:   rootbroker.AdminSession{ID: "window", Owner: "owner", State: "expired"},
		GrantExpiresAt: &expiry,
	}
	ctx = WithSessionStatusReader(ctx, func(context.Context, string, string) (rootbroker.AdminSessionView, error) {
		return view, nil
	})
	err := RequireActive(ctx, "window")
	e := failure.ToolEnvelope(err, "", false)
	if e.AuthWindow == nil || e.AuthWindow.State != "expired" || e.AuthWindow.Scope != rootbroker.AdminSessionPolicy || e.AuthWindow.ExpiresAt == nil || !expiry.Equal(*e.AuthWindow.ExpiresAt) {
		t.Fatalf("refusal: %+v", e)
	}
	view.State = "active"
	if err := RequireActive(ctx, "window"); err != nil {
		t.Fatal(err)
	}
	err = RequireActive(ctx, "other")
	e = failure.ToolEnvelope(err, "", false)
	if e.AuthWindow == nil || e.AuthWindow.ExpiresAt != nil {
		t.Fatalf("unbound window disclosed: %+v", e)
	}
}
