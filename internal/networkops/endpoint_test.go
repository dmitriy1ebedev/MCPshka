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
	if out.TotalMs < 0 || out.DNSMillis > out.TotalMs {
		t.Fatalf("timings: %+v", out)
	}
	srv.Close()
	out, _ = ProbeEndpoint(context.Background(), srv.URL, "lan")
	if out.OK || out.Stage != "connect" {
		t.Fatalf("closed port must fail at connect: %+v", out)
	}
}

func TestTailnetLookupUsesTailscaledStatus(t *testing.T) {
	old := tailscaleStatus
	defer func() { tailscaleStatus = old }()
	tailscaleStatus = func(context.Context) ([]byte, error) {
		return []byte(`{"Self":{"DNSName":"box.tail1.ts.net.","TailscaleIPs":["fd7a::1","100.64.0.5"]},"Peer":{"k":{"DNSName":"phone.tail1.ts.net.","TailscaleIPs":["100.64.0.9"]}}}`), nil
	}
	for host, want := range map[string]string{"box.tail1.ts.net": "100.64.0.5", "phone.tail1.ts.net": "100.64.0.9"} {
		if got, err := tailnetLookup(context.Background(), host); err != nil || got[0] != want {
			t.Fatalf("%s: %v %v", host, got, err)
		}
	}
	if _, err := tailnetLookup(context.Background(), "other.ts.net"); err == nil {
		t.Fatal("unknown name must not resolve")
	}
}
