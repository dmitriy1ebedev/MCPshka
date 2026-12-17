package ownerweb

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOwnerDownloadGate(t *testing.T) {
	p, _ := newConnTestPortal(t)
	path := "/owner-artifacts/" + strings.Repeat("a", 64) + "/1"
	cookie := &http.Cookie{Name: connCookie, Value: strings.Repeat("b", 64)}
	count := 0
	p.downloads = http.StripPrefix("/connections", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count++
		if r.URL.Path != path || r.Header.Get("Range") != "bytes=10-" {
			t.Fatal("wrong selection or dropped range")
		}
		w.WriteHeader(http.StatusPartialContent)
	}))
	get := func(ranged bool) *httptest.ResponseRecorder {
		r := connReq("GET", "/connections"+path, "", cookie)
		if ranged {
			r.Header.Set("Range", "bytes=10-")
		}
		w := httptest.NewRecorder()
		p.route(w, r)
		return w
	}
	page := get(false)
	if !strings.Contains(page.Body.String(), "navigator.credentials.get") ||
		!strings.Contains(page.Body.String(), "script nonce=") || get(true).Code != 404 || count != 0 {
		t.Fatal("unknown session must see only the login gate")
	}
	key := sum256(cookie.Value)
	p.sessions[key] = connSession{expires: p.now().Add(time.Minute)}
	if get(true).Code != 206 || count != 1 {
		t.Fatal("authenticated resume failed")
	}
	p.sessions[key] = connSession{expires: p.now().Add(-time.Second)}
	if get(true).Code != 404 || count != 1 {
		t.Fatal("expired session reached the store")
	}
}
