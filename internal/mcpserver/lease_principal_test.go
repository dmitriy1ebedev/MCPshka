package mcpserver

import (
	"context"
	"testing"

	"mcpshka/internal/authn"
)

func TestCardReceiptsCannotCrossAuthenticatedPrincipals(t *testing.T) {
	a := authn.WithIdentity(context.Background(), authn.Identity{ID: "owner-a"})
	b := authn.WithIdentity(context.Background(), authn.Identity{ID: "owner-b"})
	for _, name := range []string{"card_flag", "release_apply"} {
		input := map[string]any{"action": "rollback"}
		if mutationReceiptKey(a, name, "same-known-key", input) == mutationReceiptKey(b, name, "same-known-key", input) {
			t.Error("card receipt can cross authenticated principal", name)
		}
	}
}

func TestLeaseReceiptsCannotCrossAuthenticatedPrincipals(t *testing.T) {
	a := authn.WithIdentity(context.Background(), authn.Identity{ID: "owner-a", Role: "operator", Scopes: []string{"*"}})
	b := authn.WithIdentity(context.Background(), authn.Identity{ID: "owner-b", Role: "operator", Scopes: []string{"*"}})
	input := map[string]any{"path": "/root/repos/example", "owner": "same-display-owner", "idempotency_key": "same-known-key"}
	for _, name := range []string{"project_lease_acquire", "project_lease_resume", "project_lease_release", "project_lease_heartbeat"} {
		if mutationReceiptKey(a, name, "same-known-key", input) == mutationReceiptKey(b, name, "same-known-key", input) {
			t.Error("lease receipt/credential can cross authenticated principal", name)
		}
	}
}

func TestLeaseCredentialReceiptsDistinguishOAuthClients(t *testing.T) {
	a := authn.WithIdentity(context.Background(), authn.Identity{ID: "shared-owner", Source: "oauth", OAuthClientID: "client-a"})
	b := authn.WithIdentity(context.Background(), authn.Identity{ID: "shared-owner", Source: "oauth", OAuthClientID: "client-b"})
	for _, name := range []string{"project_lease_acquire", "project_lease_resume"} {
		if mutationReceiptKey(a, name, "same-key", nil) == mutationReceiptKey(b, name, "same-key", nil) {
			t.Errorf("%s receipt can cross OAuth client boundaries", name)
		}
	}
}
