package artifacts

import (
	"context"
	"net"
	"net/http/httptest"
	"testing"
)

func TestOwnerIngressRequiresAuthenticatedUnixPeerAndExactIdentity(t *testing.T) {
	target := "node.tail.ts.net:8448"
	owner := "owner@example.test"
	for _, tc := range []struct {
		name, host        string
		headers           []string
		rootPeer, allowed bool
	}{
		{"owner", target, []string{owner}, true, true},
		{"forged on other connection", target, []string{owner}, false, false},
		{"funnel absent identity", target, nil, true, false},
		{"wrong user", target, []string{"other@example.test"}, true, false},
		{"conflicting forwarded users", target, []string{owner, "other@example.test"}, true, false},
		{"different site", "other.tail.ts.net:8448", []string{owner}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("GET", "https://"+tc.host+"/owner-artifacts/exact/0", nil)
			for _, value := range tc.headers {
				r.Header.Add("Tailscale-User-Login", value)
			}
			if tc.rootPeer {
				r = r.WithContext(context.WithValue(r.Context(), ownerIngressPeerKey{}, true))
			}
			got, ok := ownerIngressIdentity(target, owner)(r)
			if ok != tc.allowed || (ok && got != owner) {
				t.Fatalf("identity mismatch %v", ok)
			}
		})
	}
	c, p := net.Pipe()
	defer c.Close()
	defer p.Close()
	if ok := ownerIngressRootPeer(c); ok {
		t.Fatal("non-Unix connection trusted")
	}
}
