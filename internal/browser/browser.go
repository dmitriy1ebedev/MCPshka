// Package browser drives headless Chromium for sites without an API (the
// GigaIDE start button, GitVerse secrets, MosHub settings).
//
// Chromium is spoken to over --remote-debugging-pipe (CDP on fds 3/4, NUL
// framed), so no debugging port is ever opened and no dependency is added.
// Each site keeps its own profile directory: the owner's one-time login (or
// imported cookies) lives there, readable only by the service user, and is
// never returned by any tool. A run is pinned to its site: navigation that
// lands on another host stops the run.
//
// Run is meant to execute as `mcpshka browser-run`, inside an MCPshka job
// whose systemd scope bounds memory, CPU and time; the box has ~3.7 GB RAM.
package browser

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var (
	// StateDir holds one profile per site and the screenshots.
	StateDir = "/var/lib/mcpshka/browser"
	// Chromium is the system browser binary.
	Chromium = "/usr/bin/chromium"
)

const (
	MaxSteps     = 40
	maxTextBytes = 8 << 10
	maxStepWait  = 60 * time.Second
	maxMessage   = 32 << 20
)

var siteName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// Step is one action. Selectors are CSS selectors.
type Step struct {
	Action    string `json:"action" jsonschema:"goto (url), wait (selector appears), click (selector), type (selector, text), text (selector or whole page), screenshot."`
	URL       string `json:"url,omitempty" jsonschema:"goto: https URL on the run's site or its subdomains."`
	Selector  string `json:"selector,omitempty" jsonschema:"CSS selector for wait, click, type, text."`
	Text      string `json:"text,omitempty" jsonschema:"type: text to enter. Never a password: log in once yourself, the profile keeps the session."`
	TimeoutMS int    `json:"timeout_ms,omitempty" jsonschema:"Per-step wait, default 15000, max 60000."`
}

// Spec is one run.
type Spec struct {
	ID      string            `json:"id"`
	Site    string            `json:"site"`
	Steps   []Step            `json:"steps"`
	Cookies []json.RawMessage `json:"cookies,omitempty"`
}

type StepResult struct {
	Action string `json:"action"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
	URL    string `json:"url,omitempty"`
}

type Result struct {
	ID              string       `json:"id"`
	Site            string       `json:"site"`
	State           string       `json:"state"` // done, failed, off_site
	Steps           []StepResult `json:"steps"`
	FinalURL        string       `json:"final_url,omitempty"`
	Title           string       `json:"title,omitempty"`
	Text            string       `json:"text,omitempty"`
	Screenshot      string       `json:"screenshot,omitempty"`
	ScreenshotSHA   string       `json:"screenshot_sha256,omitempty"`
	CookiesImported int          `json:"cookies_imported,omitempty"`
	Error           string       `json:"error,omitempty"`
}

// ValidSite accepts a lowercase DNS host name.
func ValidSite(site string) bool { return len(site) <= 253 && siteName.MatchString(site) }

// OnSite reports whether raw is an https URL on site or a subdomain of it.
func OnSite(raw, site string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == site || strings.HasSuffix(h, "."+site)
}

// Validate checks a spec before any browser starts.
func (s Spec) Validate() error {
	if !ValidSite(s.Site) {
		return errors.New("site must be a host name such as gitverse.ru")
	}
	if len(s.Steps) == 0 && len(s.Cookies) == 0 || len(s.Steps) > MaxSteps || len(s.Cookies) > 500 {
		return fmt.Errorf("1..%d steps (or cookies to import) required", MaxSteps)
	}
	for i, st := range s.Steps {
		if st.TimeoutMS < 0 || time.Duration(st.TimeoutMS)*time.Millisecond > maxStepWait || len(st.Selector) > 1024 || len(st.Text) > 4096 {
			return fmt.Errorf("step %d: selector, text or timeout out of bounds", i+1)
		}
		switch st.Action {
		case "goto":
			if !OnSite(st.URL, s.Site) {
				return fmt.Errorf("step %d: goto must stay on https://%s", i+1, s.Site)
			}
		case "wait", "click":
			if st.Selector == "" {
				return fmt.Errorf("step %d: %s needs a selector", i+1, st.Action)
			}
		case "type":
			if st.Selector == "" {
				return fmt.Errorf("step %d: type needs a selector", i+1)
			}
		case "text", "screenshot":
		default:
			return fmt.Errorf("step %d: unknown action %q", i+1, st.Action)
		}
	}
	return nil
}

// ProfileDir is the site's persistent profile.
func ProfileDir(site string) string { return filepath.Join(StateDir, "profiles", site) }

// ShotPath is a run's screenshot.
func ShotPath(id string) string { return filepath.Join(StateDir, "shots", id+".png") }

var runID = regexp.MustCompile(`^[a-f0-9]{16}$`)

// ValidID accepts a run id.
func ValidID(id string) bool { return runID.MatchString(id) }

// Run executes spec and always returns a Result describing what happened.
func Run(ctx context.Context, spec Spec) Result {
	res := Result{ID: spec.ID, Site: spec.Site, State: "failed"}
	if err := spec.Validate(); err != nil || !ValidID(spec.ID) {
		res.Error = "invalid spec"
		if err != nil {
			res.Error = err.Error()
		}
		return res
	}
	if err := os.MkdirAll(ProfileDir(spec.Site), 0o700); err != nil {
		res.Error = err.Error()
		return res
	}
	if err := os.MkdirAll(filepath.Dir(ShotPath(spec.ID)), 0o700); err != nil {
		res.Error = err.Error()
		return res
	}
	b, err := launch(ctx, ProfileDir(spec.Site))
	if err != nil {
		res.Error = err.Error()
		return res
	}
	defer b.close()
	if err := b.attach(ctx); err != nil {
		res.Error = err.Error()
		return res
	}
	if len(spec.Cookies) > 0 {
		if _, err := b.call(ctx, "Network.setCookies", map[string]any{"cookies": spec.Cookies}); err != nil {
			res.Error = "cookie import: " + err.Error()
			return res
		}
		res.CookiesImported = len(spec.Cookies)
	}
	for _, st := range spec.Steps {
		r := b.step(ctx, spec, st, &res)
		res.Steps = append(res.Steps, r)
		if !r.OK {
			if res.State != "off_site" {
				res.Error = st.Action + ": " + r.Detail
			}
			b.finish(ctx, &res)
			return res
		}
	}
	res.State = "done"
	b.finish(ctx, &res)
	return res
}

func (b *cdp) finish(ctx context.Context, res *Result) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	res.FinalURL, _ = b.evalString(c, "location.href")
	res.Title, _ = b.evalString(c, "document.title")
}

func waitFor(st Step) time.Duration {
	if st.TimeoutMS == 0 {
		return 15 * time.Second
	}
	return time.Duration(st.TimeoutMS) * time.Millisecond
}

func (b *cdp) step(ctx context.Context, spec Spec, st Step, res *Result) StepResult {
	r := StepResult{Action: st.Action}
	sel, _ := json.Marshal(st.Selector)
	c, cancel := context.WithTimeout(ctx, waitFor(st))
	defer cancel()
	var err error
	switch st.Action {
	case "goto":
		load := b.expect("Page.loadEventFired")
		if _, err = b.call(c, "Page.navigate", map[string]any{"url": st.URL}); err == nil {
			select {
			case <-load:
			case <-c.Done():
				err = errors.New("page did not finish loading in time")
			}
		}
	case "wait":
		err = b.poll(c, "!!document.querySelector("+string(sel)+")")
	case "click":
		if err = b.poll(c, "!!document.querySelector("+string(sel)+")"); err == nil {
			err = b.evalTrue(c, "(()=>{const e=document.querySelector("+string(sel)+");if(!e)return false;e.scrollIntoView({block:'center'});e.click();return true})()")
			// Give a navigation or XHR the click started a moment to begin.
			time.Sleep(700 * time.Millisecond)
		}
	case "type":
		text, _ := json.Marshal(st.Text)
		if err = b.poll(c, "!!document.querySelector("+string(sel)+")"); err == nil {
			err = b.evalTrue(c, "(()=>{const e=document.querySelector("+string(sel)+");if(!e)return false;e.focus();"+
				"const p=Object.getPrototypeOf(e),d=Object.getOwnPropertyDescriptor(p,'value');"+
				"if(d&&d.set){d.set.call(e,"+string(text)+")}else{e.textContent="+string(text)+"};"+
				"e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}));return true})()")
		}
	case "text":
		expr := "document.body?document.body.innerText:''"
		if st.Selector != "" {
			expr = "(()=>{const e=document.querySelector(" + string(sel) + ");return e?e.innerText:null})()"
		}
		var text string
		if text, err = b.evalString(c, expr); err == nil {
			if len(text) > maxTextBytes {
				text = text[:maxTextBytes] + "…"
			}
			res.Text = text
			r.Detail = fmt.Sprintf("%d bytes", len(text))
		}
	case "screenshot":
		var raw json.RawMessage
		if raw, err = b.call(c, "Page.captureScreenshot", map[string]any{"format": "png"}); err == nil {
			var shot struct {
				Data string `json:"data"`
			}
			var png []byte
			if err = json.Unmarshal(raw, &shot); err == nil {
				png, err = base64.StdEncoding.DecodeString(shot.Data)
			}
			if err == nil {
				err = os.WriteFile(ShotPath(spec.ID), png, 0o600)
			}
			if err == nil {
				sum := sha256.Sum256(png)
				res.Screenshot, res.ScreenshotSHA = ShotPath(spec.ID), hex.EncodeToString(sum[:])
			}
		}
	}
	if href, e := b.evalString(c, "location.href"); e == nil {
		r.URL = href
		if href != "about:blank" && !OnSite(href, spec.Site) {
			res.State = "off_site"
			r.Detail = "navigation left " + spec.Site + ": stopped"
			return r
		}
	}
	if err != nil {
		r.Detail = err.Error()
		return r
	}
	r.OK = true
	return r
}

// cdp is one Chromium process and one attached page session.
type cdp struct {
	cmd     *exec.Cmd
	w       *os.File
	r       *bufio.Reader
	mu      sync.Mutex
	next    int
	session string
	pending map[int]chan reply
	waiters map[string][]chan struct{}
	done    chan struct{}
	stderr  *tailBuffer
}

type reply struct {
	result json.RawMessage
	err    error
}

type message struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func launch(ctx context.Context, profile string) (*cdp, error) {
	toChrome, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	r, fromChrome, err := os.Pipe()
	if err != nil {
		toChrome.Close()
		w.Close()
		return nil, err
	}
	cmd := exec.CommandContext(ctx, Chromium, "--headless=new", "--remote-debugging-pipe", "--user-data-dir="+profile,
		"--no-first-run", "--no-default-browser-check", "--disable-gpu", "--disable-dev-shm-usage", "--disable-extensions",
		"--disable-background-networking", "--disable-sync", "--mute-audio", "--hide-scrollbars", "--window-size=1280,900",
		"--renderer-process-limit=2", "--js-flags=--max-old-space-size=256", "about:blank")
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome}
	cmd.Env = []string{"HOME=" + profile, "PATH=/usr/bin:/bin", "LANG=C.UTF-8", "XDG_CONFIG_HOME=" + profile, "XDG_CACHE_HOME=" + filepath.Join(profile, "cache")}
	stderr := &tailBuffer{limit: 4096}
	cmd.Stderr = stderr
	cmd.WaitDelay = 3 * time.Second
	if err := cmd.Start(); err != nil {
		toChrome.Close()
		fromChrome.Close()
		w.Close()
		r.Close()
		return nil, err
	}
	toChrome.Close()
	fromChrome.Close()
	b := &cdp{cmd: cmd, w: w, r: bufio.NewReaderSize(r, 1<<16), pending: map[int]chan reply{}, waiters: map[string][]chan struct{}{}, done: make(chan struct{}), stderr: stderr}
	go b.read()
	return b, nil
}

func (b *cdp) close() {
	c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	_, _ = b.callSession(c, "", "Browser.close", nil)
	cancel()
	b.w.Close()
	done := make(chan struct{})
	go func() { _ = b.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = b.cmd.Process.Kill()
		<-done
	}
}

func (b *cdp) read() {
	defer close(b.done)
	for {
		frame, err := b.r.ReadBytes(0)
		if err != nil || len(frame) > maxMessage {
			b.mu.Lock()
			for id, ch := range b.pending {
				ch <- reply{err: errors.New("browser exited: " + strings.TrimSpace(b.stderr.String()))}
				delete(b.pending, id)
			}
			b.mu.Unlock()
			return
		}
		var m message
		if json.Unmarshal(frame[:len(frame)-1], &m) != nil {
			continue
		}
		b.mu.Lock()
		if m.ID != 0 {
			if ch, ok := b.pending[m.ID]; ok {
				delete(b.pending, m.ID)
				var err error
				if m.Error != nil {
					err = errors.New(m.Error.Message)
				}
				ch <- reply{result: m.Result, err: err}
			}
		} else if m.Method != "" {
			for _, ch := range b.waiters[m.Method] {
				close(ch)
			}
			delete(b.waiters, m.Method)
		}
		b.mu.Unlock()
	}
}

// expect returns a channel closed by the next event named method.
func (b *cdp) expect(method string) <-chan struct{} {
	ch := make(chan struct{})
	b.mu.Lock()
	b.waiters[method] = append(b.waiters[method], ch)
	b.mu.Unlock()
	return ch
}

func (b *cdp) call(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return b.callSession(ctx, b.session, method, params)
}

func (b *cdp) callSession(ctx context.Context, session, method string, params any) (json.RawMessage, error) {
	b.mu.Lock()
	b.next++
	id := b.next
	ch := make(chan reply, 1)
	b.pending[id] = ch
	b.mu.Unlock()
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	if session != "" {
		msg["sessionId"] = session
	}
	raw, _ := json.Marshal(msg)
	b.mu.Lock()
	_, err := b.w.Write(append(raw, 0))
	b.mu.Unlock()
	if err != nil {
		return nil, err
	}
	select {
	case r := <-ch:
		return r.result, r.err
	case <-ctx.Done():
		b.mu.Lock()
		delete(b.pending, id)
		b.mu.Unlock()
		return nil, fmt.Errorf("%s: %w", method, ctx.Err())
	}
}

func (b *cdp) attach(ctx context.Context) error {
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	raw, err := b.callSession(c, "", "Target.createTarget", map[string]any{"url": "about:blank"})
	if err != nil {
		return fmt.Errorf("browser start: %w", err)
	}
	var t struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(raw, &t); err != nil {
		return err
	}
	raw, err = b.callSession(c, "", "Target.attachToTarget", map[string]any{"targetId": t.TargetID, "flatten": true})
	if err != nil {
		return err
	}
	var s struct {
		SessionID string `json:"sessionId"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	b.session = s.SessionID
	for _, m := range []string{"Page.enable", "Runtime.enable", "Network.enable"} {
		if _, err := b.call(c, m, nil); err != nil {
			return err
		}
	}
	return nil
}

func (b *cdp) eval(ctx context.Context, expr string) (json.RawMessage, error) {
	raw, err := b.call(ctx, "Runtime.evaluate", map[string]any{"expression": expr, "returnByValue": true, "awaitPromise": true})
	if err != nil {
		return nil, err
	}
	var out struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out.Exception != nil {
		return nil, errors.New("page script error: " + out.Exception.Text)
	}
	return out.Result.Value, nil
}

func (b *cdp) evalString(ctx context.Context, expr string) (string, error) {
	v, err := b.eval(ctx, expr)
	if err != nil {
		return "", err
	}
	var s *string
	if err := json.Unmarshal(v, &s); err != nil || s == nil {
		return "", errors.New("element not found")
	}
	return *s, nil
}

func (b *cdp) evalTrue(ctx context.Context, expr string) error {
	v, err := b.eval(ctx, expr)
	if err != nil {
		return err
	}
	if string(v) != "true" {
		return errors.New("element not found")
	}
	return nil
}

func (b *cdp) poll(ctx context.Context, expr string) error {
	for {
		if b.evalTrue(ctx, expr) == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("selector did not appear in time")
		case <-time.After(250 * time.Millisecond):
		}
	}
}

type tailBuffer struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > t.limit {
		t.buf = t.buf[len(t.buf)-t.limit:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}
