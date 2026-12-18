package authn

import (
	"context"
	"testing"
)

func TestPrincipalUsesVerifiedCredential(t *testing.T) {
	ctx := context.Background()
	oauth := func(client string) string {
		return Principal(WithIdentity(ctx, Identity{ID: "owner", Source: "oauth", OAuthClientID: client}))
	}
	if a, b := oauth("client-a"), oauth("client-b"); a == "" || b == "" || a == b || a != oauth("client-a") {
		t.Fatal("OAuth principals must be stable and scoped to the verified client")
	}
	if Principal(ctx) != "" || oauth("") != "" {
		t.Fatal("unverified client has a principal")
	}
	legacy := func(token string) string {
		t.Helper()
		a, err := New("", token)
		if err != nil {
			t.Fatal(err)
		}
		id, err := a.Authenticate(token)
		if err != nil {
			t.Fatal(err)
		}
		return Principal(WithIdentity(ctx, id))
	}
	if a, b := legacy("bearer-a"), legacy("bearer-b"); a == "" || b == "" || a == b || a != legacy("bearer-a") {
		t.Fatal("legacy principals must distinguish verified bearer tokens")
	}
}
