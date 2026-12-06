package adminops

import (
	"context"
	"errors"
	"testing"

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
