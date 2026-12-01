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
