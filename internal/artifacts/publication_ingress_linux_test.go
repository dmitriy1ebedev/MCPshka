package artifacts

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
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
			r := httptest.NewRequest("GET", "http://localhost/exact/0", nil)
			r.Header.Set("X-Forwarded-Host", tc.host)
			r.Header.Set("X-Forwarded-Proto", "https")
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

func TestOwnerServeUnixDownloadContract(t *testing.T) {
	const host = "node.tail.ts.net:8448"
	const owner = "owner@example.test"
	privateDir := func() string {
		d := t.TempDir()
		if err := os.Chmod(d, 0700); err != nil {
			t.Fatal(err)
		}
		return d
	}
	store, err := OpenPublicationStore(privateDir(), scope(1<<20))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	opens := 0
	pub, err := store.Publish(context.Background(), PublicationRequest{
		Principal: "bridge-owner", Audience: owner, Key: "unix-contract", TTL: time.Hour,
		Files: []PublicationInput{fixture("sample.txt", "0123456789", &opens)},
	})
	if err != nil {
		t.Fatal(err)
	}
	v, err := NewPublicationVerifier("https://" + host)
	if err != nil {
		t.Fatal(err)
	}
	ln, srv, err := NewOwnerArtifactListener(store, v, privateDir(), owner)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	path := pub.Files[0].DownloadPath
	// Model Serve's mount stripping and Unix rewrite, not a direct request
	// to the external URL. The kernel peer check is exercised separately.
	check := func(method, suffix, span string, status int, body string, edit func(*http.Request)) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, "https://"+host+path+suffix, nil)
		if span != "" {
			r.Header.Set("Range", span)
		}
		http.StripPrefix(ownerServeMount, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("X-Forwarded-Host", r.Host)
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("Tailscale-User-Login", owner)
			r.Host = "localhost"
			r = r.WithContext(context.WithValue(r.Context(), ownerIngressPeerKey{}, true))
			if edit != nil {
				edit(r)
			}
			srv.Handler.ServeHTTP(w, r)
		})).ServeHTTP(w, r)
		if w.Code != status || (status < 300 && w.Body.String() != body) {
			t.Fatalf("%s %s: got %d %q, want %d %q", method, span, w.Code, w.Body.String(), status, body)
		}
	}
	check("HEAD", "", "", 200, "", nil)
	check("GET", "", "bytes=2-5", 206, "2345", nil)
	check("GET", "", "", 200, "0123456789", nil)
	check("GET", "?key=other", "", 404, "", nil)
	for name, edit := range map[string]func(*http.Request){
		"anonymous":      func(r *http.Request) { r.Header.Del("Tailscale-User-Login") },
		"other":          func(r *http.Request) { r.Header.Set("Tailscale-User-Login", "other@example.test") },
		"spoof":          func(r *http.Request) { *r = *r.WithContext(context.Background()) },
		"duplicate host": func(r *http.Request) { r.Header.Add("X-Forwarded-Host", host) },
		"missing host":   func(r *http.Request) { r.Header.Del("X-Forwarded-Host") },
		"wrong host":     func(r *http.Request) { r.Host = host },
		"wrong proto":    func(r *http.Request) { r.Header.Set("X-Forwarded-Proto", "http") },
		"funnel":         func(r *http.Request) { r.Header.Set("Tailscale-Funnel-Request", "?1") },
		"double mount":   func(r *http.Request) { r.URL.Path = path },
		"encoded":        func(r *http.Request) { r.URL.RawPath = r.URL.Path[:len(r.URL.Path)-1] + "%30" },
	} {
		t.Log(name)
		check("GET", "", "", 404, "", edit)
	}
	if err := store.Revoke("bridge-owner", pub.ID); err != nil {
		t.Fatal(err)
	}
	check("GET", "", "", 410, "", nil)
}
