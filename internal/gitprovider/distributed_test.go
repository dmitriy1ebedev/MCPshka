package gitprovider

import (
	"context"
	"encoding/json"
	"mcpshka/internal/distributedci"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCIProbeQuotaUnknownAndExhausted(t *testing.T) {
	for _, body := range []string{"{}", "{\"included_minutes\":2000,\"total_minutes_used\":1990}", "{\"included_minutes\":2000,\"total_minutes_used\":10}"} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/user":
				w.Write([]byte("{\"login\":\"dmitriy1ebedev\"}"))
			case "/repos/dmitriy1ebedev/mcpshka/actions/permissions":
				w.Write([]byte("{\"enabled\":true}"))
			case "/users/dmitriy1ebedev/settings/billing/actions":
				w.Write([]byte(body))
			default:
				w.Write([]byte("{}"))
			}
		}))
		c := &Client{site: GitHub, base: s.URL, http: s.Client(), token: func(Site) (string, error) { return "fixture", nil }}
		p := CIProvider{Client: c}
		e := p.Probe(context.Background())
		if (e == nil) != strings.Contains(body, "used\":10") {
			t.Fatal(body, e)
		}
		s.Close()
	}
}
func TestParseCIResultRejectsDuplicateAndUnknownFields(t *testing.T) {
	o := distributedci.Observation{Provider: "github", State: "PASS", RunID: 4}
	b, _ := json.Marshal(o)
	raw := []byte(time.Now().Format(time.RFC3339) + " " + distributedci.ResultMarker + string(b) + "\n")
	if _, e := ParseCIResult(raw); e != nil {
		t.Fatal(e)
	}
	if _, e := ParseCIResult(append(raw, raw...)); e == nil {
		t.Fatal("duplicate accepted")
	}
	if _, e := ParseCIResult([]byte(distributedci.ResultMarker + "{\"unknown\":true}")); e == nil {
		t.Fatal("unknown field accepted")
	}
}
func TestCIDownloadRejectsRedirectWithoutCredentialLeak(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", "http://evil.invalid/log")
		w.WriteHeader(302)
	}))
	defer s.Close()
	c := &Client{site: GitHub, base: s.URL, http: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, token: func(Site) (string, error) { return "fixture", nil }}
	if _, e := c.ciRequest(context.Background(), "GET", "/jobs/1/logs", nil); e == nil {
		t.Fatal("untrusted download allowed")
	}
}
