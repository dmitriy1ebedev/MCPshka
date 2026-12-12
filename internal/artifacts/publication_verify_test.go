package artifacts

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type publicationRoundTrip func(*http.Request) (*http.Response, error)

func (f publicationRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPublicationVerifiedHTTPSOnlyFromRegisteredOrigin(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := OpenPublicationStore(dir, scope(1024))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	count := 0
	p, err := s.Publish(context.Background(), PublicationRequest{Principal: "owner", Audience: "tailnet", Key: "proof", TTL: time.Hour, Files: []PublicationInput{fixture("notes.txt", "hello", &count)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://node.tail.ts.net:8448", "https://user@node.tail.ts.net:8448", "https://example.com", "https://node.tail.ts.net/new", "https://node.tail.ts.net?token=redacted"} {
		if _, err := NewPublicationVerifier(bad); err == nil {
			t.Fatalf("invalid origin accepted: %s", bad)
		}
	}
	v, err := NewPublicationVerifier("https://node.tail.ts.net:8448")
	if err != nil {
		t.Fatal(err)
	}
	ok := s.DownloadHandler(func(*http.Request) (string, bool) { return "tailnet", true })
	states := []string{}
	v.client.Transport = publicationRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "node.tail.ts.net:8448" || r.URL.Scheme != "https" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "" {
			t.Fatalf("wrong probe target")
		}
		states = append(states, r.Method+":"+r.Header.Get("Range"))
		w := httptest.NewRecorder()
		ok.ServeHTTP(w, r)
		return w.Result(), nil
	})
	links, err := v.Verify(context.Background(), p)
	if err != nil || len(links) != 1 || !strings.HasPrefix(links[0].URL, "https://node.tail.ts.net:8448/") {
		t.Fatalf("probe: %+v %v", links, err)
	}
	if strings.Join(states, ",") != "HEAD:,GET:bytes=0-0,GET:" {
		t.Fatalf("wrong probes %v", states)
	}
	v.client.Transport = publicationRoundTrip(func(r *http.Request) (*http.Response, error) {
		w := httptest.NewRecorder()
		ok.ServeHTTP(w, r)
		resp := w.Result()
		if r.Method == "GET" && r.Header.Get("Range") == "" {
			resp.Body.Close()
			resp.Body = io.NopCloser(strings.NewReader("wrong"))
		}
		return resp, nil
	})
	if links, err = v.Verify(context.Background(), p); err == nil || len(links) != 0 {
		t.Fatalf("content mismatch yielded a link: %+v %v", links, err)
	}
}
func TestPublicationRejectsRedirectAndForbiddenIngress(t *testing.T) {
	v, err := NewPublicationVerifier("https://node.tail.ts.net")
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 64)
	p := Publication{ID: id, Status: "STAGED", Files: []PublishedFile{{Name: "notes.txt", Size: 5, SHA256: strings.Repeat("b", 64), MIME: "text/plain", DownloadPath: "/owner-artifacts/" + id + "/0"}}}
	calls := 0
	v.client.Transport = publicationRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		w := httptest.NewRecorder()
		w.Header().Set("Location", "https://other.example/")
		w.WriteHeader(302)
		return w.Result(), nil
	})
	if links, err := v.Verify(context.Background(), p); err == nil || len(links) != 0 || calls != 1 {
		t.Fatalf("redirect followed, or emitted a link: %d %v", calls, err)
	}
}
