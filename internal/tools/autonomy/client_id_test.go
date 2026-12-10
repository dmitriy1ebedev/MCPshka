package autonomy

import (
	"testing"

	"mcpshka/internal/authn"
)

func TestAuditClientIDDistinguishesOAuthGrants(t *testing.T) {
	for _, client := range []string{"claude", "codex"} {
		if got := callClientID(authn.Identity{ID: "openai-tunnel", OAuthClientID: client}, nil); got != client {
			t.Fatalf("got %q for client %q", got, client)
		}
	}
}
