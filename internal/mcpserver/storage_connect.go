package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/jobs"
	"mcpshka/internal/storagefabric"
)

// Web connect lets the owner authorize a cloud from any browser (phone,
// tablet, computer): storage_connect returns a one-time link on the public
// HTTPS origin, the provider redirects back to /storage/callback, MCPshka
// exchanges the code with PKCE and hands the token to the root vault. rclone
// authorize needs a browser on the same machine (redirect to localhost), which
// an iPad cannot provide.

// storageAppsPath holds the owner's OAuth app registrations (client id and
// secret per provider); the controller reads it, tokens never land here.
var storageAppsPath = "/var/lib/mcpshka/secrets/storage-oauth.json"

const storageConnectTTL = 10 * time.Minute

type storageOAuthApp struct {
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"`
}

type storageProviderOAuth struct {
	AuthURL, TokenURL string
	Scope             string
	Extra             url.Values
}

var storageOAuthProviders = map[string]storageProviderOAuth{
	"drive": {AuthURL: "https://accounts.google.com/o/oauth2/v2/auth", TokenURL: "https://oauth2.googleapis.com/token",
		Scope: "https://www.googleapis.com/auth/drive", Extra: url.Values{"access_type": {"offline"}, "prompt": {"consent"}}},
	"yandex": {AuthURL: "https://oauth.yandex.ru/authorize", TokenURL: "https://oauth.yandex.ru/token",
		Extra: url.Values{"force_confirm": {"yes"}}},
	"dropbox": {AuthURL: "https://www.dropbox.com/oauth2/authorize", TokenURL: "https://api.dropboxapi.com/oauth2/token",
		Extra: url.Values{"token_access_type": {"offline"}}},
}

var storageAppValue = regexp.MustCompile(`^[A-Za-z0-9._~-]{8,256}$`)

type storageConnectPending struct {
	Provider, Owner, Verifier string
	Expires                   time.Time
}

type storageConnectState struct {
	mu      sync.Mutex
	pending map[string]storageConnectPending
	// http and accept are swapped by tests.
	http   *http.Client
	accept func(ctx context.Context, provider, owner, token string) error
	now    func() time.Time
}

var storageWeb = &storageConnectState{
	pending: map[string]storageConnectPending{},
	http:    &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	accept:  storageVaultAccept,
	now:     time.Now,
}

func storageVaultAccept(ctx context.Context, provider, owner, token string) error {
	raw, err := json.Marshal(storagefabric.Request{Action: "auth_accept", Provider: provider, Owner: owner, Token: token})
	if err != nil || len(raw) > 4096 {
		return errors.New("storage token exceeds budget")
	}
	out, err := brokerclient.Run(ctx, "storage", string(raw))
	if err != nil {
		return err
	}
	var r storagefabric.Result
	if json.Unmarshal(out, &r) != nil {
		return errors.New("invalid vault response")
	}
	return nil
}

func loadStorageApps() (map[string]storageOAuthApp, error) {
	apps := map[string]storageOAuthApp{}
	raw, err := os.ReadFile(storageAppsPath)
	if errors.Is(err, os.ErrNotExist) {
		return apps, nil
	}
	if err != nil {
		return nil, err
	}
	if len(raw) > 16384 || json.Unmarshal(raw, &apps) != nil {
		return nil, errors.New("storage OAuth app file invalid")
	}
	return apps, nil
}

func saveStorageApp(provider string, app storageOAuthApp) error {
	if _, ok := storageOAuthProviders[provider]; !ok {
		return errors.New("provider must be drive, yandex or dropbox")
	}
	if !storageAppValue.MatchString(app.ClientID) || !storageAppValue.MatchString(app.ClientSecret) {
		return errors.New("client_id and client_secret must be 8-256 URL-safe characters")
	}
	apps, err := loadStorageApps()
	if err != nil {
		return err
	}
	apps[provider] = app
	raw, _ := json.MarshalIndent(apps, "", "  ")
	tmp := storageAppsPath + ".tmp"
	if err = os.WriteFile(tmp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(tmp, storageAppsPath)
}

func storageRedirectURI() (string, error) {
	origin, err := originConfigured()
	if err != nil {
		return "", err
	}
	return origin + "/storage/callback", nil
}

func randomURLToken(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// begin records a one-time pending connect and returns its public link.
func (s *storageConnectState) begin(provider, owner string) (string, time.Time, error) {
	if _, ok := storageOAuthProviders[provider]; !ok {
		return "", time.Time{}, errors.New("provider must be drive, yandex or dropbox")
	}
	apps, err := loadStorageApps()
	if err != nil {
		return "", time.Time{}, err
	}
	if _, ok := apps[provider]; !ok {
		return "", time.Time{}, fmt.Errorf("no OAuth app for %s yet: register one and call storage_oauth_app_set (see storage_connect description)", provider)
	}
	origin, err := originConfigured()
	if err != nil {
		return "", time.Time{}, err
	}
	state := randomURLToken(24)
	now := s.now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, p := range s.pending {
		if now.After(p.Expires) {
			delete(s.pending, k)
		}
	}
	if len(s.pending) >= 16 {
		return "", time.Time{}, errors.New("too many pending cloud connects; wait for them to expire")
	}
	exp := now.Add(storageConnectTTL)
	s.pending[state] = storageConnectPending{Provider: provider, Owner: owner, Verifier: randomURLToken(48), Expires: exp}
	return origin + "/storage/connect/" + state, exp, nil
}

func (s *storageConnectState) take(state string, consume bool) (storageConnectPending, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.pending[state]
	if !ok || s.now().After(p.Expires) {
		delete(s.pending, state)
		return storageConnectPending{}, false
	}
	if consume {
		delete(s.pending, state)
	}
	return p, true
}

func storagePage(w http.ResponseWriter, status int, title, text string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><html lang="ru"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title><style>body{font:18px -apple-system,system-ui,sans-serif;margin:12vh 8vw;color:#222}h1{font-size:24px}</style></head><body><h1>%s</h1><p>%s</p></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(text))
}

// connect redirects the browser to the provider's consent page.
func (s *storageConnectState) connect(w http.ResponseWriter, r *http.Request) {
	state := strings.TrimPrefix(r.URL.Path, "/storage/connect/")
	p, ok := s.take(state, false)
	if !ok || r.Method != http.MethodGet {
		storagePage(w, http.StatusNotFound, "Ссылка недействительна", "Ссылка устарела или уже использована. Попросите в чате новую: «подключи облако».")
		return
	}
	apps, err := loadStorageApps()
	redirect, rerr := storageRedirectURI()
	app, has := apps[p.Provider]
	if err != nil || rerr != nil || !has {
		storagePage(w, http.StatusServiceUnavailable, "Облако не настроено", "Нет OAuth-приложения для этого облака.")
		return
	}
	cfg := storageOAuthProviders[p.Provider]
	challenge := sha256.Sum256([]byte(p.Verifier))
	q := url.Values{"response_type": {"code"}, "client_id": {app.ClientID}, "redirect_uri": {redirect}, "state": {state},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"}}
	if cfg.Scope != "" {
		q.Set("scope", cfg.Scope)
	}
	for k, v := range cfg.Extra {
		q[k] = v
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, cfg.AuthURL+"?"+q.Encode(), http.StatusFound)
}

// callback exchanges the code and stores the token in the root vault.
func (s *storageConnectState) callback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p, ok := s.take(q.Get("state"), true)
	if !ok || r.Method != http.MethodGet {
		storagePage(w, http.StatusBadRequest, "Ссылка недействительна", "Ссылка устарела или уже использована. Попросите в чате новую.")
		return
	}
	if e := q.Get("error"); e != "" {
		storagePage(w, http.StatusOK, "Доступ не выдан", "Облако вернуло отказ ("+e+"). Можно попробовать ещё раз.")
		return
	}
	code := q.Get("code")
	if code == "" || len(code) > 2048 {
		storagePage(w, http.StatusBadRequest, "Нет кода", "Облако не вернуло код авторизации.")
		return
	}
	token, err := s.exchange(r.Context(), p, code)
	if err == nil {
		err = s.accept(r.Context(), p.Provider, p.Owner, token)
	}
	if err != nil {
		storagePage(w, http.StatusBadGateway, "Не получилось", "Код получен, но сохранить доступ не удалось: "+err.Error())
		return
	}
	storagePage(w, http.StatusOK, "Готово", "Облако подключено к MCPshka. Окно можно закрыть и вернуться в чат.")
}

func (s *storageConnectState) exchange(ctx context.Context, p storageConnectPending, code string) (string, error) {
	apps, err := loadStorageApps()
	if err != nil {
		return "", err
	}
	app, ok := apps[p.Provider]
	redirect, rerr := storageRedirectURI()
	if !ok || rerr != nil {
		return "", errors.New("cloud OAuth app missing")
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect},
		"client_id": {app.ClientID}, "client_secret": {app.ClientSecret}, "code_verifier": {p.Verifier}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, storageOAuthProviders[p.Provider].TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return "", errors.New("provider token endpoint unreachable")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 65536))
	var t struct {
		Access    string `json:"access_token"`
		Refresh   string `json:"refresh_token"`
		Type      string `json:"token_type"`
		ExpiresIn int64  `json:"expires_in"`
		Error     string `json:"error"`
	}
	if json.Unmarshal(body, &t) != nil || resp.StatusCode != http.StatusOK || t.Access == "" {
		reason := t.Error
		if reason == "" {
			reason = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		return "", errors.New("provider refused the code: " + reason)
	}
	if t.Refresh == "" {
		return "", errors.New("provider issued no refresh token; access would expire within hours")
	}
	if t.Type == "" {
		t.Type = "Bearer"
	}
	out := map[string]any{"access_token": t.Access, "refresh_token": t.Refresh, "token_type": t.Type,
		"client_id": app.ClientID, "client_secret": app.ClientSecret}
	if t.ExpiresIn > 0 {
		out["expiry"] = s.now().Add(time.Duration(t.ExpiresIn) * time.Second).UTC().Format(time.RFC3339)
	}
	raw, _ := json.Marshal(out)
	return string(raw), nil
}

func registerStorageConnectRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/storage/connect/", storageWeb.connect)
	mux.HandleFunc("/storage/callback", storageWeb.callback)
}

type StorageConnectInput struct {
	Provider       string `json:"provider" jsonschema:"drive, yandex or dropbox"`
	IdempotencyKey string `json:"idempotency_key"`
}
type StorageConnectOutput struct {
	Provider  string    `json:"provider"`
	URL       string    `json:"url,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitempty"`
	Next      string    `json:"next"`
}
type StorageOAuthAppInput struct {
	Provider       string `json:"provider" jsonschema:"drive, yandex or dropbox"`
	ClientID       string `json:"client_id"`
	ClientSecret   string `json:"client_secret" jsonschema:"Stored in the controller's private secrets file; never returned."`
	IdempotencyKey string `json:"idempotency_key"`
}

func storageAppSetup(provider string) string {
	redirect, err := storageRedirectURI()
	if err != nil {
		redirect = "<public HTTPS origin>/storage/callback"
	}
	switch provider {
	case "drive":
		return "Google Cloud Console → APIs & Services: включить Google Drive API; OAuth consent screen (External, добавить себя тестовым пользователем); Credentials → Create OAuth client ID → Web application, Authorized redirect URI " + redirect + "."
	case "yandex":
		return "oauth.yandex.ru → Создать приложение → платформа «Веб-сервисы», Redirect URI " + redirect + ", доступы Яндекс.Диска (чтение и запись)."
	case "dropbox":
		return "dropbox.com/developers/apps → Create app → Scoped access, Full Dropbox или App folder; Redirect URI " + redirect + "; разрешения files.content.read/write, files.metadata.read/write."
	}
	return ""
}

func registerStorageConnect(r *toolRegistry, m *jobs.Manager) {
	addTool(r, &mcp.Tool{Name: "storage_connect", Description: "Connect a cloud (drive, yandex, dropbox) from any browser: returns a one-time link (10 min) on the MCPshka HTTPS origin. Open it, sign in to the provider and allow access; the token goes straight to the root vault, nothing to copy. Needs the provider's OAuth app registered once with storage_oauth_app_set; without it, next explains how.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in StorageConnectInput) (*mcp.CallToolResult, StorageConnectOutput, error) {
		if _, e := m.Policy().DecideCommand("mcpshka-storage-connect", nil); e != nil {
			return nil, StorageConnectOutput{}, e
		}
		out := StorageConnectOutput{Provider: in.Provider}
		apps, err := loadStorageApps()
		if err != nil {
			return nil, out, err
		}
		if _, ok := apps[in.Provider]; !ok {
			if _, known := storageOAuthProviders[in.Provider]; !known {
				return nil, out, errors.New("provider must be drive, yandex or dropbox")
			}
			out.Next = "Сначала один раз зарегистрируйте OAuth-приложение: " + storageAppSetup(in.Provider) + " Затем storage_oauth_app_set с client_id и client_secret."
			return nil, out, nil
		}
		link, exp, err := storageWeb.begin(in.Provider, uploadOwner(ctx))
		if err != nil {
			return nil, out, err
		}
		out.URL, out.ExpiresAt = link, exp
		out.Next = "Откройте ссылку в любом браузере, войдите и разрешите доступ; затем проверьте storage_auth_status."
		return nil, out, nil
	})
	addTool(r, &mcp.Tool{Name: "storage_oauth_app_set", Description: "Register the owner's OAuth app (client id and secret) for drive, yandex or dropbox, used by storage_connect. Stored in the controller's private secrets file, never returned.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in StorageOAuthAppInput) (*mcp.CallToolResult, StorageConnectOutput, error) {
		if _, e := m.Policy().DecideCommand("mcpshka-storage-connect", nil); e != nil {
			return nil, StorageConnectOutput{}, e
		}
		if err := saveStorageApp(in.Provider, storageOAuthApp{ClientID: in.ClientID, ClientSecret: in.ClientSecret}); err != nil {
			return nil, StorageConnectOutput{}, err
		}
		return nil, StorageConnectOutput{Provider: in.Provider, Next: "Готово. Теперь storage_connect provider=" + in.Provider + "."}, nil
	})
}
