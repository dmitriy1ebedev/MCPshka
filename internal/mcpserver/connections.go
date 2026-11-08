package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mcpshka/internal/lanelink"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mcpshka/internal/brokerclient"
	"mcpshka/internal/haprovider"
	"mcpshka/internal/storagefabric"
)

// «Подключения» is the owner's settings page on the public HTTPS origin: one
// Face ID (root broker scope connections_portal, a one-shot grant bound to a
// browser cookie) opens a 30-minute session from any browser, the iPhone
// included. Every external connection MCPshka uses is listed with its
// observed state and where to get it. Tokens are write-only: checked at the
// provider first, then stored atomically 0400 for the service; the page never
// returns a secret, only account, rights, expiry and the last four characters.
// Clouds reuse the storage OAuth redirect flow (callback on this origin, not
// localhost) and Codex signs in by device code, so no step needs a browser on
// H96 itself.

const (
	connSessionTTL   = 30 * time.Minute
	connLoginTTL     = 5 * time.Minute
	connCookie       = "mcpshka_conn"
	connLoginCookie  = "mcpshka_conn_login"
	connMaxBody      = 16384
	connStorageOwner = "connections-portal"
)

// ConnCheck is what a provider confirmed about a token. Never a secret.
type ConnCheck struct {
	OK      bool   `json:"ok"`
	Account string `json:"account,omitempty"`
	Scopes  string `json:"scopes,omitempty"`
	Expires string `json:"expires,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

type connProvider struct {
	ID, Group, Title, Kind string // kind: token, cloud, agent, form
	Why, Hint, HintURL     string
	Path                   string
	check                  func(ctx context.Context, c *http.Client, token string) ConnCheck
}

// ConnStatus is one row of the page.
type ConnStatus struct {
	ID       string           `json:"id"`
	Group    string           `json:"group"`
	Title    string           `json:"title"`
	Kind     string           `json:"kind"`
	Why      string           `json:"why"`
	Hint     string           `json:"hint,omitempty"`
	HintURL  string           `json:"hint_url,omitempty"`
	State    string           `json:"state"`
	Last4    string           `json:"last4,omitempty"`
	Updated  string           `json:"updated,omitempty"`
	Redirect string           `json:"redirect_uri,omitempty"`
	App      bool             `json:"app,omitempty"`
	Fields   []ConnFieldView  `json:"fields,omitempty"`
	Check    *ConnCheck       `json:"check,omitempty"`
	Lane     *lanelink.Status `json:"lane,omitempty"`
}

var connStateDir = "/var/lib/mcpshka"

// Lane MCP port (docs/LANE_MCP_PORT.md): Lane on this host publishes the
// local MCP endpoint; MCPshka's own OAuth/bearer still guards it.
var (
	laneBase     = lanelink.DefaultBase
	laneLocalURL = "http://127.0.0.1:8765"
	// Card states: online is connected; pending waits for the code in Lane.
	laneCardState = map[string]string{"online": "connected", "pending": "pending", "unpaired": "missing", "no_lane": "missing", "offline": "offline", "paused": "paused", "error": "invalid"}
)

func (p *connPortal) lane() *lanelink.Link {
	return &lanelink.Link{Base: laneBase, HTTP: p.http, State: connPath("lane/link.json")}
}

func connPath(rel string) string { return filepath.Join(connStateDir, rel) }

func connHeaders(req *http.Request, h map[string]string) {
	req.Header.Set("User-Agent", "mcpshka-connections")
	for k, v := range h {
		req.Header.Set(k, v)
	}
}

// connGet calls a provider API with a bounded body and decodes JSON.
func connGet(ctx context.Context, c *http.Client, url string, h map[string]string) (int, map[string]any, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	connHeaders(req, h)
	resp, err := c.Do(req)
	if err != nil {
		return 0, nil, nil, errors.New("provider unreachable")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	return resp.StatusCode, body, resp.Header, nil
}

func connStr(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

// connSimple builds a check that passes on HTTP 200 and names the account.
func connSimple(url func(token string) string, headers func(token string) map[string]string, account string) func(context.Context, *http.Client, string) ConnCheck {
	return func(ctx context.Context, c *http.Client, token string) ConnCheck {
		code, body, _, err := connGet(ctx, c, url(token), headers(token))
		switch {
		case err != nil:
			return ConnCheck{Detail: err.Error()}
		case code == http.StatusUnauthorized || code == http.StatusForbidden:
			return ConnCheck{Detail: fmt.Sprintf("провайдер отклонил токен (HTTP %d)", code)}
		case code != http.StatusOK:
			return ConnCheck{Detail: fmt.Sprintf("HTTP %d", code)}
		}
		out := ConnCheck{OK: true, Account: connStr(body, account)}
		if r, ok := body["result"].(map[string]any); ok && out.Account == "" {
			out.Account = connStr(r, account)
		}
		return out
	}
}

func bearer(t string) map[string]string { return map[string]string{"Authorization": "Bearer " + t} }

func checkGitHub(ctx context.Context, c *http.Client, token string) ConnCheck {
	code, body, h, err := connGet(ctx, c, "https://api.github.com/user", map[string]string{"Authorization": "Bearer " + token, "Accept": "application/vnd.github+json", "X-GitHub-Api-Version": "2022-11-28"})
	if err != nil {
		return ConnCheck{Detail: err.Error()}
	}
	if code != http.StatusOK {
		return ConnCheck{Detail: fmt.Sprintf("GitHub отклонил токен (HTTP %d)", code)}
	}
	out := ConnCheck{OK: true, Account: connStr(body, "login"), Expires: h.Get("GitHub-Authentication-Token-Expiration")}
	if s := h.Get("X-OAuth-Scopes"); s != "" {
		out.Scopes = s
	} else {
		out.Scopes = "fine-grained (права заданы в настройках токена)"
	}
	return out
}

func checkMosHub(ctx context.Context, c *http.Client, token string) ConnCheck {
	h := map[string]string{"PRIVATE-TOKEN": token}
	code, body, _, err := connGet(ctx, c, "https://hub.mos.ru/api/v4/user", h)
	if err != nil {
		return ConnCheck{Detail: err.Error()}
	}
	if code != http.StatusOK {
		return ConnCheck{Detail: fmt.Sprintf("MosHub отклонил токен (HTTP %d)", code)}
	}
	out := ConnCheck{OK: true, Account: connStr(body, "username")}
	if code, self, _, err := connGet(ctx, c, "https://hub.mos.ru/api/v4/personal_access_tokens/self", h); err == nil && code == http.StatusOK {
		if list, ok := self["scopes"].([]any); ok {
			var s []string
			for _, v := range list {
				if t, ok := v.(string); ok {
					s = append(s, t)
				}
			}
			out.Scopes = strings.Join(s, ", ")
			if !strings.Contains(out.Scopes, "api") {
				out.Detail = "нет права api: forge_ci moshub не сможет публиковать"
			}
		}
		out.Expires = connStr(self, "expires_at")
	}
	return out
}

func haBase() string {
	if u := strings.TrimRight(os.Getenv("MCPSHKA_HA_URL"), "/"); u != "" {
		return u
	}
	return haprovider.DefaultURL
}

// connCatalog is every connection the page offers, in display order. Kind
// "planned" rows only explain what is coming; they accept nothing.
var connCatalog = []connProvider{
	{ID: "github", Group: "Код и CI", Title: "GitHub", Kind: "token", Path: "github/api_token",
		Why:     "зеркало main, race-доля и fuzz в Actions, PR (forge_ci provider=github)",
		Hint:    "Fine-grained token на репозиторий mcpshka: Contents, Actions, Workflows, Pull requests — Read and write; срок до года.",
		HintURL: "https://github.com/settings/personal-access-tokens/new", check: checkGitHub},
	{ID: "gitverse", Group: "Код и CI", Title: "GitVerse", Kind: "token", Path: "gitverse/api_token",
		Why:     "полный CI-шлюз snapshot-contracts, зеркало main, сборка MosHub-образа",
		Hint:    "Профиль → Настройки → Токены доступа: репозитории и Actions (чтение и запись).",
		HintURL: "https://gitverse.ru/settings",
		check: connSimple(func(string) string { return "https://api.gitverse.ru/user" }, func(t string) map[string]string {
			return map[string]string{"Authorization": "Bearer " + t, "Accept": "application/vnd.gitverse.object+json;version=1"}
		}, "login")},
	{ID: "moshub", Group: "Код и CI", Title: "MosHub", Kind: "token", Path: "moshub/api_token",
		Why:     "race-доля CI на раннерах MosHub, реестр offline-образа",
		Hint:    "Personal access token с правами api, read_repository, write_repository, read_registry, write_registry.",
		HintURL: "https://hub.mos.ru/-/user_settings/personal_access_tokens", check: checkMosHub},
	{ID: "sourcecraft", Group: "Код и CI", Title: "SourceCraft", Kind: "token", Path: "sourcecraft/token",
		Why:     "запасная CI-площадка и зеркало main",
		Hint:    "Персональный токен с доступом к репозиторию lda6994/mcpshka и CI.",
		HintURL: "https://sourcecraft.dev",
		check:   connSimple(func(string) string { return "https://api.sourcecraft.tech/repos/lda6994/mcpshka" }, bearer, "name")},
	{ID: "gitflic", Group: "Код и CI", Title: "GitFlic", Kind: "token", Path: "gitflic/token",
		Why:     "запасная CI-площадка (contracts, fuzz, vet)",
		Hint:    "Настройки → API-токены: доступ к проекту и CI.",
		HintURL: "https://gitflic.ru/settings/oauth/token",
		check: connSimple(func(string) string { return "https://api.gitflic.ru/user/me" }, func(t string) map[string]string {
			return map[string]string{"Authorization": "token " + t}
		}, "username")},
	{ID: "drive", Group: "Облака", Title: "Google Диск", Kind: "cloud", Why: "бэкапы и обмен файлами (storage_*)"},
	{ID: "yandex", Group: "Облака", Title: "Яндекс Диск", Kind: "cloud", Why: "бэкапы и обмен файлами (storage_*)"},
	{ID: "yandexdav", Group: "Облака", Title: "Яндекс Диск по паролю приложения", Kind: "form", Why: "без регистрации OAuth-приложения: логин и пароль приложения (WebDAV)",
		Hint: "Яндекс ID → Безопасность → Пароли приложений → «Файлы (WebDAV)» → создать; логин — ваш адрес без @yandex.ru.", HintURL: "https://id.yandex.ru/security/app-passwords"},
	{ID: "dropbox", Group: "Облака", Title: "Dropbox", Kind: "cloud", Why: "бэкапы и обмен файлами (storage_*)"},
	{ID: "onedrive", Group: "Облака", Title: "OneDrive", Kind: "cloud", Why: "ещё одно хранилище бэкапов"},
	{ID: "mailru", Group: "Облака", Title: "Облако Mail.ru", Kind: "form", Why: "российское хранилище бэкапов (WebDAV)",
		Hint: "Почта → Настройки → Безопасность → Пароли для внешних приложений → создать с доступом к Облаку (WebDAV).", HintURL: "https://account.mail.ru/user/2-step-auth/passwords/"},
	{ID: "webdav", Group: "Облака", Title: "WebDAV / Nextcloud", Kind: "form", Why: "своё хранилище",
		Hint: "Nextcloud: Файлы → Настройки → адрес WebDAV; пароль — Настройки → Безопасность → пароль приложения."},
	{ID: "s3", Group: "Облака", Title: "S3 (Yandex Object Storage, Backblaze B2)", Kind: "form", Why: "дешёвое хранилище бэкапов с версиями",
		Hint: "Yandex Cloud: сервисный аккаунт с ролью storage.editor → статический ключ доступа.", HintURL: "https://console.yandex.cloud/"},
	{ID: "codex", Group: "ИИ-агенты", Title: "Codex (ChatGPT)", Kind: "agent",
		Why:  "агент agent_task/roadmap_run codex",
		Hint: "Вход по одноразовому коду: откройте ссылку на любом устройстве и введите код — localhost не нужен."},
	{ID: "claude", Group: "ИИ-агенты", Title: "Claude Code (токен агентов)", Kind: "token", Path: "secrets/claude.oauth_token",
		Why:  "отдельный долгоживущий токен агентов, чтобы не трогать вход интерактивной сессии",
		Hint: "На любом компьютере с Claude Code: `claude setup-token` → вставьте токен sk-ant-oat01-…", check: checkClaudeToken},
	{ID: "homeassistant", Group: "Дом", Title: "Home Assistant", Kind: "token", Path: "secrets/ha.token",
		Why:  "ha_* инструменты: состояния, автоматизации, сервисы",
		Hint: "Home Assistant → Профиль → Безопасность → Долгосрочные токены доступа → Создать.",
		check: func(ctx context.Context, c *http.Client, token string) ConnCheck {
			return connSimple(func(string) string { return haBase() + "/api/" }, bearer, "message")(ctx, c, token)
		}},
	{ID: "telegram", Group: "Уведомления", Title: "Telegram-бот", Kind: "token", Path: "secrets/telegram.bot_token",
		Why:     "уведомления и вопросы владельцу (подключение готовится; токен сохраняется уже сейчас)",
		Hint:    "@BotFather → /newbot → токен вида 123456:ABC…",
		HintURL: "https://t.me/BotFather",
		check:   connSimple(func(t string) string { return "https://api.telegram.org/bot" + t + "/getMe" }, func(string) map[string]string { return nil }, "username")},
	{ID: "ntfy", Group: "Уведомления", Title: "ntfy", Kind: "form", Why: "push на телефон без Telegram",
		Hint: "Приложение ntfy → подписаться на свою тему; токен нужен только для закрытого сервера.", HintURL: "https://ntfy.sh"},
	{ID: "lane", Group: "Сеть", Title: "MCP-порт через Lane", Kind: "lane", Why: "публичный адрес для ChatGPT и Claude без ручных туннелей"},
	{ID: "tailscale", Group: "Сеть", Title: "Tailscale", Kind: "form", Why: "ключи узлов и ACL tailnet (удалённый раннер на ноутбуке)",
		Hint: "Admin console → Settings → Keys → Generate API key.", HintURL: "https://login.tailscale.com/admin/settings/keys"},
	{ID: "cloudflare", Group: "Сеть", Title: "Cloudflare", Kind: "form", Why: "туннель и DNS портала",
		Hint: "My Profile → API Tokens → Create Token (Zone DNS Edit, Cloudflare Tunnel Edit).", HintURL: "https://dash.cloudflare.com/profile/api-tokens"},
	{ID: "restic", Group: "Бэкапы", Title: "restic", Kind: "form", Why: "пароль и репозиторий шифрованных бэкапов",
		Hint: "Придумайте длинный пароль и сохраните его ещё и вне H96 — без него бэкап не открыть."},
}

func connFind(id string) (connProvider, bool) {
	for _, p := range connCatalog {
		if p.ID == id {
			return p, true
		}
	}
	return connProvider{}, false
}

// validConnToken rejects what cannot be a token before any network call.
func validConnToken(t string) error {
	if len(t) < 8 || len(t) > 4096 {
		return errors.New("токен должен быть от 8 до 4096 символов")
	}
	for _, r := range t {
		if r <= ' ' || r == 0x7f {
			return errors.New("в токене есть пробелы или управляющие символы")
		}
	}
	return nil
}

// connWriteToken replaces the token file atomically, readable by the service
// only. The previous file is left untouched until the rename.
func connWriteToken(rel, token string) error {
	path := connPath(rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".conn-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.WriteString(token); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o400)
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func connReadToken(rel string) (string, time.Time, bool) {
	path := connPath(rel)
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() || st.Size() > 8192 {
		return "", time.Time{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", time.Time{}, false
	}
	t := strings.TrimSpace(string(raw))
	return t, st.ModTime(), t != ""
}

func last4(t string) string {
	if len(t) < 12 {
		return "…"
	}
	return "…" + t[len(t)-4:]
}

type connSession struct {
	expires time.Time
}

type connLogin struct {
	binding string
	expires time.Time
}

type connPortal struct {
	mu       sync.Mutex
	sessions map[string]connSession // sha256(cookie) → session
	logins   map[string]connLogin   // grant id → pending login
	checks   map[string]ConnCheck   // last observed check per provider
	http     *http.Client
	now      func() time.Time
	broker   func(ctx context.Context, family string, args ...string) (json.RawMessage, error)
	storage  *storageConnectState
}

var connWeb = &connPortal{
	sessions: map[string]connSession{},
	logins:   map[string]connLogin{},
	checks:   map[string]ConnCheck{},
	http:     &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	now:      time.Now,
	broker: func(ctx context.Context, family string, args ...string) (json.RawMessage, error) {
		raw, err := brokerclient.Run(ctx, family, args...)
		if err != nil {
			return nil, err
		}
		if !json.Valid(raw) {
			return nil, errors.New("invalid broker response")
		}
		return raw, nil
	},
	storage: storageWeb,
}

func sum256(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }

func connRandomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (p *connPortal) gc(now time.Time) {
	for k, s := range p.sessions {
		if now.After(s.expires) {
			delete(p.sessions, k)
		}
	}
	for k, l := range p.logins {
		if now.After(l.expires) {
			delete(p.logins, k)
		}
	}
}

func (p *connPortal) authed(r *http.Request) bool {
	c, err := r.Cookie(connCookie)
	if err != nil || len(c.Value) < 32 || len(c.Value) > 128 {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	p.gc(now)
	s, ok := p.sessions[sum256(c.Value)]
	return ok && now.Before(s.expires)
}

func connSetCookie(w http.ResponseWriter, name, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/connections", MaxAge: maxAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode})
}

func connReadBody(r *http.Request, v any) error {
	if r.ContentLength > connMaxBody {
		return errors.New("слишком большой запрос")
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, connMaxBody+1))
	if err != nil || len(raw) > connMaxBody {
		return errors.New("слишком большой запрос")
	}
	if json.Unmarshal(raw, v) != nil {
		return errors.New("некорректный JSON")
	}
	return nil
}

// login starts a Face ID grant bound to a fresh browser secret.
func (p *connPortal) login(w http.ResponseWriter, r *http.Request) {
	id := connRandomHex(16)
	secret := connRandomHex(32)
	binding := sum256(secret)
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	raw, err := p.broker(ctx, "passkey", "connections-begin", id, binding)
	if err != nil {
		portalJSON(w, map[string]string{"error": "Face ID недоступен: " + err.Error()}, http.StatusServiceUnavailable)
		return
	}
	var pub struct {
		Options json.RawMessage `json:"options"`
	}
	if json.Unmarshal(raw, &pub) != nil || len(pub.Options) == 0 {
		portalJSON(w, map[string]string{"error": "Face ID недоступен"}, http.StatusServiceUnavailable)
		return
	}
	p.mu.Lock()
	p.gc(p.now())
	if len(p.logins) >= 8 {
		p.mu.Unlock()
		portalJSON(w, map[string]string{"error": "слишком много незавершённых входов; подождите 5 минут"}, http.StatusTooManyRequests)
		return
	}
	p.logins[id] = connLogin{binding: binding, expires: p.now().Add(connLoginTTL)}
	p.mu.Unlock()
	connSetCookie(w, connLoginCookie, id+"."+secret, int(connLoginTTL/time.Second))
	portalJSON(w, map[string]any{"id": id, "options": pub.Options}, http.StatusOK)
}

// session turns a confirmed grant into a 30-minute session cookie.
func (p *connPortal) session(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(connLoginCookie)
	id, secret, ok := strings.Cut(func() string {
		if err != nil {
			return ""
		}
		return c.Value
	}(), ".")
	if !ok || len(id) != 32 || len(secret) != 64 {
		portalJSON(w, map[string]string{"error": "вход не начат или устарел"}, http.StatusForbidden)
		return
	}
	binding := sum256(secret)
	p.mu.Lock()
	l, found := p.logins[id]
	if found {
		delete(p.logins, id)
	}
	p.mu.Unlock()
	if !found || p.now().After(l.expires) || subtle.ConstantTimeCompare([]byte(l.binding), []byte(binding)) != 1 {
		portalJSON(w, map[string]string{"error": "вход не начат или устарел"}, http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	if _, err := p.broker(ctx, "passkey", "connections-consume", id, binding); err != nil {
		portalJSON(w, map[string]string{"error": "Face ID не подтверждён: " + err.Error()}, http.StatusForbidden)
		return
	}
	token := connRandomHex(32)
	exp := p.now().Add(connSessionTTL)
	p.mu.Lock()
	p.gc(p.now())
	p.sessions[sum256(token)] = connSession{expires: exp}
	p.mu.Unlock()
	connSetCookie(w, connLoginCookie, "", -1)
	connSetCookie(w, connCookie, token, int(connSessionTTL/time.Second))
	portalJSON(w, map[string]any{"ok": true, "expires_at": exp.UTC().Format(time.RFC3339)}, http.StatusOK)
}

func (p *connPortal) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(connCookie); err == nil {
		p.mu.Lock()
		delete(p.sessions, sum256(c.Value))
		p.mu.Unlock()
	}
	connSetCookie(w, connCookie, "", -1)
	portalJSON(w, map[string]bool{"ok": true}, http.StatusOK)
}

func (p *connPortal) cloudStates(ctx context.Context) map[string]string {
	out := map[string]string{}
	raw, err := json.Marshal(storagefabric.Request{Action: "providers", Owner: connStorageOwner})
	if err != nil {
		return out
	}
	res, err := p.broker(ctx, "storage", string(raw))
	if err != nil {
		return out
	}
	var r storagefabric.Result
	if json.Unmarshal(res, &r) != nil {
		return out
	}
	for _, pr := range r.Providers {
		out[pr.ID] = pr.State + "/" + pr.Authenticated
	}
	return out
}

// statuses observes every row; token rows show their last check, if any.
func (p *connPortal) statuses(ctx context.Context) []ConnStatus {
	apps, _ := loadStorageApps()
	clouds := p.cloudStates(ctx)
	redirect, _ := storageRedirectURI()
	var out []ConnStatus
	for _, c := range connCatalog {
		s := ConnStatus{ID: c.ID, Group: c.Group, Title: c.Title, Kind: c.Kind, Why: c.Why, Hint: c.Hint, HintURL: c.HintURL}
		switch c.Kind {
		case "token":
			if t, mod, ok := connReadToken(c.Path); ok {
				s.State, s.Last4, s.Updated = "saved", last4(t), mod.UTC().Format("2006-01-02")
				p.mu.Lock()
				if ch, ok := p.checks[c.ID]; ok {
					chc := ch
					s.Check = &chc
					s.State = map[bool]string{true: "connected", false: "invalid"}[ch.OK]
				}
				p.mu.Unlock()
			} else {
				s.State = "missing"
			}
		case "cloud":
			s.Hint = "«Подключить» откроет обычный вход в сервис. После входа браузер покажет пустую страницу 127.0.0.1 — скопируйте её адрес и вставьте сюда."
			if _, ok := apps[c.ID]; ok {
				s.App = true
			}
			if c.ID != "onedrive" {
				s.Redirect = redirect
			}
			if strings.HasPrefix(clouds[c.ID], "credential_present/") {
				s.State = "connected"
			} else {
				s.State = "missing"
			}
		case "agent":
			// The broker's `codex login status` line decides (owner 03.11.2026:
			// «Logged in using ChatGPT», but the card still said «проверьте вход»).
			s.State = "unknown"
			if line := p.agentStatus(ctx, c.ID); line != "" {
				s.Check = &ConnCheck{OK: strings.HasPrefix(line, "Logged in"), Detail: line}
				s.State = map[bool]string{true: "connected", false: "missing"}[s.Check.OK]
			}
		case "form":
			v, mod := readForm(c.ID)
			s.Fields = formView(c.ID, v)
			if v == nil {
				s.State = "missing"
				break
			}
			s.State, s.Updated = "saved", mod.UTC().Format("2006-01-02")
			p.mu.Lock()
			if ch, ok := p.checks[c.ID]; ok {
				chc := ch
				s.Check = &chc
				s.State = map[bool]string{true: "connected", false: "invalid"}[ch.OK]
			}
			p.mu.Unlock()
		case "lane":
			st, err := p.lane().Status(ctx)
			if err != nil {
				st = lanelink.Status{State: "error", Detail: err.Error()}
			}
			s.Lane = &st
			s.State = laneCardState[st.State]
		default:
			s.State = "planned"
		}
		out = append(out, s)
	}
	out = append(out, brainStatuses()...)
	return out
}

func (p *connPortal) check(ctx context.Context, c connProvider, token string) ConnCheck {
	if c.check == nil {
		return ConnCheck{Detail: "проверка не поддерживается"}
	}
	ch := c.check(ctx, p.http, token)
	if len(ch.Detail) > 300 {
		ch.Detail = ch.Detail[:300]
	}
	p.mu.Lock()
	p.checks[c.ID] = ch
	p.mu.Unlock()
	return ch
}

func (p *connPortal) api(w http.ResponseWriter, r *http.Request) {
	if !p.authed(r) {
		portalJSON(w, map[string]string{"error": "нужен вход через Face ID"}, http.StatusUnauthorized)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	action := strings.TrimPrefix(r.URL.Path, "/connections/api/")
	if action == "issues" || strings.HasPrefix(action, "issues/") {
		issuesAPI(ctx, w, r, strings.TrimPrefix(strings.TrimPrefix(action, "issues"), "/"))
		return
	}
	if action == "catalog" && r.Method == http.MethodGet {
		portalJSON(w, map[string]any{"connections": p.statuses(ctx)}, http.StatusOK)
		return
	}
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	var in struct {
		ID, Token, ClientID, ClientSecret, Landed string
		Fields                                    map[string]string
		Enabled                                   bool
	}
	if err := connReadBody(r, &in); err != nil {
		portalJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
		return
	}
	if action == "brain" {
		if err := setBrain(in.ID, in.Enabled); err != nil {
			portalJSON(w, map[string]string{"error": err.Error()}, http.StatusBadRequest)
			return
		}
		portalJSON(w, map[string]any{"ok": true}, http.StatusOK)
		return
	}
	c, ok := connFind(in.ID)
	if !ok {
		portalJSON(w, map[string]string{"error": "неизвестное подключение"}, http.StatusBadRequest)
		return
	}
	fail := func(msg string, code int) { portalJSON(w, map[string]string{"error": msg}, code) }
	switch action {
	case "token":
		if c.Kind != "token" {
			fail("это подключение не принимает токен", http.StatusBadRequest)
			return
		}
		token := strings.TrimSpace(in.Token)
		if err := validConnToken(token); err != nil {
			fail(err.Error(), http.StatusBadRequest)
			return
		}
		ch := p.check(ctx, c, token)
		if !ch.OK {
			fail("не сохранён: "+ch.Detail, http.StatusUnprocessableEntity)
			return
		}
		if err := connWriteToken(c.Path, token); err != nil {
			fail("проверен, но не сохранён: "+err.Error(), http.StatusInternalServerError)
			return
		}
		portalJSON(w, map[string]any{"ok": true, "check": ch, "last4": last4(token)}, http.StatusOK)
	case "check":
		if c.Kind != "token" {
			fail("проверка доступна только для токенов", http.StatusBadRequest)
			return
		}
		t, _, has := connReadToken(c.Path)
		if !has {
			fail("токен ещё не сохранён", http.StatusNotFound)
			return
		}
		portalJSON(w, map[string]any{"ok": true, "check": p.check(ctx, c, t)}, http.StatusOK)
	case "cloud-app":
		if c.Kind != "cloud" {
			fail("это не облако", http.StatusBadRequest)
			return
		}
		if err := saveStorageApp(c.ID, storageOAuthApp{ClientID: strings.TrimSpace(in.ClientID), ClientSecret: strings.TrimSpace(in.ClientSecret)}); err != nil {
			fail(err.Error(), http.StatusBadRequest)
			return
		}
		portalJSON(w, map[string]bool{"ok": true}, http.StatusOK)
	case "cloud-connect":
		if c.Kind != "cloud" {
			fail("это не облако", http.StatusBadRequest)
			return
		}
		link, _, err := p.storage.begin(c.ID, connStorageOwner)
		if err != nil {
			fail(err.Error(), http.StatusBadRequest)
			return
		}
		portalJSON(w, map[string]string{"url": link}, http.StatusOK)
	case "lane-pair", "lane-rotate", "lane-remove":
		if c.Kind != "lane" {
			fail("это не MCP-порт", http.StatusBadRequest)
			return
		}
		l := p.lane()
		var err error
		switch action {
		case "lane-pair":
			host, _ := os.Hostname()
			var st lanelink.Status
			if st, err = l.Pair(ctx, "MCPshka "+host, laneLocalURL); err == nil {
				portalJSON(w, st, http.StatusOK)
				return
			}
		case "lane-rotate":
			err = l.Rotate(ctx)
		default:
			err = l.Remove(ctx)
		}
		if err != nil {
			fail(err.Error(), http.StatusBadGateway)
			return
		}
		portalJSON(w, map[string]bool{"ok": true}, http.StatusOK)
	case "ci-secret":
		if c.ID != "moshub" {
			fail("секрет CI есть только у MosHub", http.StatusBadRequest)
			return
		}
		if err := pushMosHubSecret(ctx, p.http); err != nil {
			fail(err.Error(), http.StatusBadGateway)
			return
		}
		portalJSON(w, map[string]bool{"ok": true}, http.StatusOK)
	case "form", "form-check":
		f, isForm := connForms[c.ID]
		if c.Kind != "form" || !isForm {
			fail("это подключение не форма", http.StatusBadRequest)
			return
		}
		v, _ := readForm(c.ID)
		if action == "form" {
			var err error
			if v, err = formValues(c.ID, in.Fields); err != nil {
				fail(err.Error(), http.StatusBadRequest)
				return
			}
		} else if v == nil {
			fail("ещё не сохранено", http.StatusNotFound)
			return
		}
		ch := f.check(ctx, p.http, v)
		if len(ch.Detail) > 300 {
			ch.Detail = ch.Detail[:300]
		}
		p.mu.Lock()
		p.checks[c.ID] = ch
		p.mu.Unlock()
		if !ch.OK {
			fail("не сохранено: "+ch.Detail, http.StatusUnprocessableEntity)
			return
		}
		if action == "form" {
			if err := writeForm(c.ID, v); err != nil {
				fail("проверено, но не сохранено: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
		portalJSON(w, map[string]any{"ok": true, "check": ch}, http.StatusOK)
	case "cloud-start":
		if c.Kind != "cloud" {
			fail("это не облако", http.StatusBadRequest)
			return
		}
		link, err := cloudWeb.begin(c.ID)
		if err != nil {
			fail(err.Error(), http.StatusBadGateway)
			return
		}
		portalJSON(w, map[string]string{"url": link}, http.StatusOK)
	case "cloud-finish":
		if c.Kind != "cloud" {
			fail("это не облако", http.StatusBadRequest)
			return
		}
		token, err := cloudWeb.finish(c.ID, in.Landed)
		if err == nil && c.ID == "onedrive" {
			token, err = oneDriveDrive(ctx, p.http, token)
		}
		if err == nil {
			err = storageWeb.accept(ctx, c.ID, connStorageOwner, token)
		}
		if err != nil {
			fail(err.Error(), http.StatusUnprocessableEntity)
			return
		}
		portalJSON(w, map[string]bool{"ok": true}, http.StatusOK)
	case "agent-login", "agent-status":
		if c.ID != "codex" {
			fail("вход поддержан только для Codex", http.StatusBadRequest)
			return
		}
		verb := "codex-status"
		if action == "agent-login" {
			verb = "codex-begin"
		}
		raw, err := p.broker(ctx, "agent-login", verb)
		if err != nil {
			fail(err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	default:
		http.NotFound(w, r)
	}
}

// page serves the single-page UI with a per-response script nonce.
func (p *connPortal) page(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	nonce := connRandomHex(16)
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = io.WriteString(w, strings.Replace(connectionsHTML, "<script>", "<script nonce=\""+nonce+"\">", 1))
}

func (p *connPortal) route(w http.ResponseWriter, r *http.Request) {
	if !portalGuard(w, r) {
		return
	}
	switch path := r.URL.Path; {
	case path == "/connections" || path == "/connections/":
		p.page(w, r)
	case path == "/connections/issues":
		issuesPage(w, r)
	case path == "/connections/login" && r.Method == http.MethodPost:
		p.login(w, r)
	case path == "/connections/session" && r.Method == http.MethodPost:
		p.session(w, r)
	case path == "/connections/logout" && r.Method == http.MethodPost:
		p.logout(w, r)
	case strings.HasPrefix(path, "/connections/api/"):
		p.api(w, r)
	default:
		http.NotFound(w, r)
	}
}

func registerConnectionsRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/connections", connWeb.route)
	mux.HandleFunc("/connections/", connWeb.route)
}

// connGroups keeps the catalog order of groups for the page.
func connGroups() []string {
	seen := map[string]int{}
	var out []string
	for i, c := range connCatalog {
		if _, ok := seen[c.Group]; !ok {
			seen[c.Group] = i
			out = append(out, c.Group)
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return seen[out[a]] < seen[out[b]] })
	return out
}

// agentStatus returns the first `codex login status` line via the broker
// (bounded; empty when unavailable).
func (p *connPortal) agentStatus(ctx context.Context, id string) string {
	if id != "codex" || p.broker == nil {
		return ""
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	raw, err := p.broker(cctx, "agent-login", "codex-status")
	if err != nil {
		return ""
	}
	var r struct {
		Message, State, Status string
	}
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	for _, v := range []string{r.Message, r.Status, r.State} {
		if strings.HasPrefix(v, "Logged in") || strings.HasPrefix(v, "Not logged in") {
			return v
		}
	}
	return ""
}
