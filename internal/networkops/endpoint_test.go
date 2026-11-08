package networkops

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEndpointProbeRefusesForeignHosts(t *testing.T) {
	for _, u := range []string{"https://example.com", "https://8.8.8.8", "ftp://h.ts.net", "https://u:p@h.ts.net"} {
		if _, err := ProbeEndpoint(context.Background(), u, ""); err == nil {
			t.Fatalf("%s must be refused", u)
		}
	}
	if _, err := ProbeEndpoint(context.Background(), "https://h.ts.net", "vpn"); err == nil {
		t.Fatal("unknown via must be refused")
	}
}

func TestEndpointProbeReportsStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer srv.Close()
	out, err := ProbeEndpoint(context.Background(), srv.URL, "")
	if err != nil || !out.OK || out.StatusCode != 204 || out.Via != "lan" || !strings.HasPrefix(out.Dialed, "127.0.0.1:") {
		t.Fatalf("%+v %v", out, err)
	}
	srv.Close()
	out, _ = ProbeEndpoint(context.Background(), srv.URL, "lan")
	if out.OK || out.Stage != "connect" {
		t.Fatalf("closed port must fail at connect: %+v", out)
	}
}
