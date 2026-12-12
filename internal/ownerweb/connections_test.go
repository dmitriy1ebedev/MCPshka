package ownerweb

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const connTestOrigin = "https://h96.example"

func newConnTestPortal(t *testing.T) (*connPortal, *[]string) {
	t.Helper()
	t.Setenv("MCPSHKA_PASSKEY_ORIGIN", connTestOrigin)
	old := connStateDir
	connStateDir = t.TempDir()
	t.Cleanup(func() { connStateDir = old })
	oldLane := laneBase
	laneBase = "http://127.0.0.1:1" // hermetic: never the real Lane on H96
	t.Cleanup(func() { laneBase = oldLane })
	var mu sync.Mutex
	var calls []string
	p := &connPortal{
		sessions: map[string]connSession{}, logins: map[string]connLogin{}, checks: map[string]ConnCheck{},
		http: http.DefaultClient, now: time.Now,
		broker: func(_ context.Context, family string, args ...string) (json.RawMessage, error) {
			mu.Lock()
			calls = append(calls, family+" "+strings.Join(args, " "))
			mu.Unlock()
			switch {
			case family == "passkey" && args[0] == "connections-begin":
				if len(args[1]) != 32 || len(args[2]) != 64 {
					return nil, errors.New("bad grant identity")
				}
				return json.RawMessage(`{"state":"PENDING","options":{"publicKey":{"challenge":"AA"}}}`), nil
			case family == "passkey" && args[0] == "connections-consume":
				return json.RawMessage(`{"state":"CONSUMED"}`), nil
			case family == "admin-session" && args[0] == "window":
				return json.RawMessage(`{"state":"active","id":"window-one","owner":"owner-a","grant_expires_at":"2026-01-02T03:04:05Z"}`), nil
			case family == "admin-session" && args[0] == "pending":
				return json.RawMessage(`[{"owner":"owner-a","purpose":"Обновление","approval_url":"/approval/00112233445566778899aabbccddeeff"}]`), nil
			case family == "admin-session" && args[0] == "close" && len(args) == 3 && args[1] == "window-one" && args[2] == "owner-a":
				return json.RawMessage(`{"state":"closed"}`), nil
			case family == "admin-session" && args[0] == "renew-current":
				return json.RawMessage(`{"state":"pending","approval_url":"https://h96.example/approval/fc7cc864"}`), nil
			case family == "storage":
				return json.RawMessage(`{"state":"observed","providers":[{"id":"drive","state":"credential_present","authenticated":"unverified"}]}`), nil
			}
			return nil, errors.New("unexpected broker call")
		},
	}
	return p, &calls
}

func connReq(method, path, body string, cookies ...*http.Cookie) *http.Request {
	r := httptest.NewRequest(method, connTestOrigin+path, strings.NewReader(body))
	r.Host = "h96.example"
	if method == http.MethodPost {
		r.Header.Set("Origin", connTestOrigin)
		r.Header.Set("Content-Type", "application/json")
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	return r
}

func cookieNamed(rr *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rr.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

func connLoginFlow(t *testing.T, p *connPortal) *http.Cookie {
	t.Helper()
	rr := httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, "/connections/login", "{}"))
	if rr.Code != http.StatusOK {
		t.Fatalf("login %d %s", rr.Code, rr.Body)
	}
	pending := cookieNamed(rr, connLoginCookie)
	if pending == nil || !pending.HttpOnly || !pending.Secure || pending.SameSite != http.SameSiteStrictMode || pending.Path != "/connections" {
		t.Fatalf("login cookie not locked down: %+v", pending)
	}
	rr = httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, "/connections/session", "{}", pending))
	if rr.Code != http.StatusOK {
		t.Fatalf("session %d %s", rr.Code, rr.Body)
	}
	s := cookieNamed(rr, connCookie)
	if s == nil || !s.HttpOnly || !s.Secure {
		t.Fatalf("session cookie missing: %+v", s)
	}
	// The pending grant is single use.
	rr = httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, "/connections/session", "{}", pending))
	if rr.Code != http.StatusForbidden {
		t.Fatalf("replayed grant accepted: %d", rr.Code)
	}
	return s
}

func TestConnectionsAPINeedsFaceIDSession(t *testing.T) {
	p, calls := newConnTestPortal(t)
	rr := httptest.NewRecorder()
	p.route(rr, connReq(http.MethodGet, "/connections/api/catalog", ""))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("catalog without session: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, "/connections/api/token", `{"id":"github","token":"ghp_abcdefghijkl"}`, &http.Cookie{Name: connCookie, Value: strings.Repeat("a", 64)}))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("forged session accepted: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	r := connReq(http.MethodPost, "/connections/login", "{}")
	r.Header.Set("Origin", "https://evil.example")
	p.route(rr, r)
	if rr.Code != http.StatusForbidden || len(*calls) != 0 {
		t.Fatalf("cross-origin login reached the broker: %d %v", rr.Code, *calls)
	}
}

func TestConnectionsFaceIDRenewalRequiresOwnerAndSameOrigin(t *testing.T) {
	p, calls := newConnTestPortal(t)
	const path = "/connections/api/renew-face-id"
	rr := httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, path, "{}"))
	if rr.Code != http.StatusUnauthorized || len(*calls) != 0 {
		t.Fatalf("unauthenticated renewal reached broker: %d", rr.Code)
	}
	session := connLoginFlow(t, p)
	before := len(*calls)
	rr = httptest.NewRecorder()
	r := connReq(http.MethodPost, path, "{}", session)
	r.Header.Set("Origin", "https://evil.example")
	p.route(rr, r)
	if rr.Code != http.StatusForbidden || len(*calls) != before {
		t.Fatalf("cross-origin renewal reached broker: %d", rr.Code)
	}
	rr = httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, path, "{}", session))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "/approval/fc7cc864") || len(*calls) != before+1 || (*calls)[before] != "admin-session renew-current" {
		t.Fatalf("renewal did not return challenge: %d %s", rr.Code, rr.Body)
	}
}

func TestConnectionsTokenIsCheckedBeforeWriteAndNeverReturned(t *testing.T) {
	p, _ := newConnTestPortal(t)
	session := connLoginFlow(t, p)
	accept := true
	saved := connCatalog
	t.Cleanup(func() { connCatalog = saved })
	connCatalog = append([]connProvider{{ID: "fake", Group: "Код и CI", Title: "Fake", Kind: "token", Path: "fake/api_token",
		check: func(_ context.Context, _ *http.Client, token string) ConnCheck {
			if !accept {
				return ConnCheck{Detail: "провайдер отклонил токен (HTTP 401)"}
			}
			return ConnCheck{OK: true, Account: "owner"}
		}}}, saved...)

	accept = false
	rr := httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, "/connections/api/token", `{"id":"fake","token":"secret-token-0001"}`, session))
	if rr.Code != http.StatusUnprocessableEntity {
		t.Fatalf("rejected token: %d %s", rr.Code, rr.Body)
	}
	if _, err := os.Stat(filepath.Join(connStateDir, "fake/api_token")); !os.IsNotExist(err) {
		t.Fatal("a rejected token was written")
	}

	accept = true
	rr = httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, "/connections/api/token", `{"id":"fake","token":"secret-token-0002"}`, session))
	if rr.Code != http.StatusOK || strings.Contains(rr.Body.String(), "secret-token") {
		t.Fatalf("save: %d %s", rr.Code, rr.Body)
	}
	st, err := os.Stat(filepath.Join(connStateDir, "fake/api_token"))
	if err != nil || st.Mode().Perm() != 0o400 {
		t.Fatalf("token file: %v %v", st, err)
	}
	raw, _ := os.ReadFile(filepath.Join(connStateDir, "fake/api_token"))
	if string(raw) != "secret-token-0002" {
		t.Fatalf("stored %q", raw)
	}
	// Replacing a read-only token still works (atomic rename).
	rr = httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, "/connections/api/token", `{"id":"fake","token":"secret-token-0003"}`, session))
	if raw, _ := os.ReadFile(filepath.Join(connStateDir, "fake/api_token")); rr.Code != http.StatusOK || string(raw) != "secret-token-0003" {
		t.Fatalf("replace: %d %q", rr.Code, raw)
	}

	rr = httptest.NewRecorder()
	p.route(rr, connReq(http.MethodGet, "/connections/api/catalog", "", session))
	body := rr.Body.String()
	if rr.Code != http.StatusOK || strings.Contains(body, "secret-token") || !strings.Contains(body, `"last4":"…0003"`) || !strings.Contains(body, `"state":"connected"`) {
		t.Fatalf("catalog: %d %s", rr.Code, body)
	}
	var cat struct{ Connections []ConnStatus }
	_ = json.Unmarshal(rr.Body.Bytes(), &cat)
	for _, c := range cat.Connections {
		if c.ID == "drive" && c.State != "connected" {
			t.Fatalf("drive state %q", c.State)
		}
	}
}

func TestConnectionsRejectsBadInput(t *testing.T) {
	p, _ := newConnTestPortal(t)
	session := connLoginFlow(t, p)
	for _, body := range []string{`{"id":"nope","token":"abcdefghijk"}`, `{"id":"github","token":"short"}`, `{"id":"github","token":"has space inside"}`, `{"id":"drive","token":"abcdefghijk"}`, `not json`} {
		rr := httptest.NewRecorder()
		p.route(rr, connReq(http.MethodPost, "/connections/api/token", body, session))
		if rr.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", body, rr.Code)
		}
	}
	rr := httptest.NewRecorder()
	p.route(rr, connReq(http.MethodPost, "/connections/api/token", `{"id":"github","token":"`+strings.Repeat("a", connMaxBody)+`"}`, session))
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("oversized body: %d", rr.Code)
	}
}

func TestConnectionsPageHasNonceCSP(t *testing.T) {
	p, _ := newConnTestPortal(t)
	rr := httptest.NewRecorder()
	p.route(rr, connReq(http.MethodGet, "/connections", ""))
	csp := rr.Header().Get("Content-Security-Policy")
	if rr.Code != http.StatusOK || !strings.Contains(csp, "script-src 'nonce-") || strings.Contains(csp, "unsafe-eval") {
		t.Fatalf("page: %d %q", rr.Code, csp)
	}
	nonce := strings.TrimSuffix(strings.SplitN(strings.SplitN(csp, "'nonce-", 2)[1], "'", 2)[0], "'")
	if !strings.Contains(rr.Body.String(), `<script nonce="`+nonce+`">`) || strings.Contains(rr.Body.String(), "innerHTML") {
		t.Fatal("script not bound to the nonce or uses innerHTML")
	}
}

func TestConnectionsPageShowsReleaseSummary(t *testing.T) {
	p, _ := newConnTestPortal(t)
	oldRelease, oldTrain := ReleaseVersion, TrainSummary
	t.Cleanup(func() { ReleaseVersion, TrainSummary = oldRelease, oldTrain })
	ReleaseVersion = func(context.Context) string {
		return "0.20.1 · поезд 0.20.0 + 1 карточка (MCP-293) <test>"
	}
	const train = "поезд: 1 карточек с 0.20.0, следующий ~02.12 03:00"
	TrainSummary = func(context.Context) string { return train }
	rr := httptest.NewRecorder()
	p.route(rr, connReq(http.MethodGet, "/connections", ""))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "MCP-293) &lt;test&gt;") || !strings.Contains(rr.Body.String(), train) {
		t.Fatalf("release summary missing from page: %d", rr.Code)
	}
}

func TestConnectionsCatalogIsConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range connCatalog {
		if seen[c.ID] || c.Title == "" || c.Group == "" || c.Why == "" {
			t.Fatalf("bad row %+v", c.ID)
		}
		seen[c.ID] = true
		switch c.Kind {
		case "token":
			if c.Path == "" || c.check == nil || filepath.IsAbs(c.Path) || strings.Contains(c.Path, "..") {
				t.Fatalf("token row %s", c.ID)
			}
		case "cloud":
			if _, ok := cloudBackends[c.ID]; !ok {
				t.Fatalf("cloud row %s has no rclone backend", c.ID)
			}
		case "form":
			if _, ok := connForms[c.ID]; !ok {
				t.Fatalf("form row %s has no fields", c.ID)
			}
		case "agent", "lane":
		default:
			t.Fatalf("kind %s", c.Kind)
		}
	}
	if len(connGroups()) < 6 {
		t.Fatalf("groups %v", connGroups())
	}
}

func TestConnectionsFaceIDPanel(t *testing.T) {
	p, calls := newConnTestPortal(t)
	rr := httptest.NewRecorder()
	p.route(rr, connReq(http.MethodGet, "/connections/api/face-id", ""))
	if rr.Code != http.StatusUnauthorized || len(*calls) != 0 {
		t.Fatalf("unauthenticated panel accessed broker: status=%d calls=%v", rr.Code, *calls)
	}
	session := connLoginFlow(t, p)
	rr = httptest.NewRecorder()
	p.route(rr, connReq(http.MethodGet, "/connections/api/face-id", "", session))
	if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "grant_expires_at") || !strings.Contains(rr.Body.String(), "Обновление") {
		t.Fatalf("panel: %d %s", rr.Code, rr.Body)
	}
	for _, attempt := range []struct {
		id, origin string
		code       int
	}{
		{"window-one", "https://other.example", http.StatusForbidden},
		{"old-window", connTestOrigin, http.StatusConflict},
		{"window-one", connTestOrigin, http.StatusOK},
	} {
		r := connReq(http.MethodPost, "/connections/api/close-face-id", `{"id":"`+attempt.id+`","owner":"forged"}`, session)
		r.Header.Set("Origin", attempt.origin)
		rr = httptest.NewRecorder()
		p.route(rr, r)
		if rr.Code != attempt.code {
			t.Fatalf("close %s: %d %s", attempt.id, rr.Code, rr.Body)
		}
	}
	var closed []string
	for _, call := range *calls {
		if strings.HasPrefix(call, "admin-session close ") {
			closed = append(closed, call)
		}
	}
	if len(closed) != 1 || closed[0] != "admin-session close window-one owner-a" {
		t.Fatalf("unexpected closes: %v", closed)
	}
}
