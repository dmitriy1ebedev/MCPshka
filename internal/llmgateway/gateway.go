// Package llmgateway sends small, filtered texts to an OpenAI-compatible
// endpoint (a self-hosted FreeLLMAPI or any free-tier provider) for cheap
// work the main model should not spend context on: summarising a big tool
// result inside code_run, classifying journals, the night review pilot.
// Nothing leaves the host without Filter; every send is journalled (who,
// bytes, sha256, verdict) and never the text itself. No config — no sends.
package llmgateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	DefaultConfigPath = "/etc/mcpshka/llm.json"
	maxReply          = 256 << 10
)

// Config is /etc/mcpshka/llm.json. KeyFile is optional (a local FreeLLMAPI
// may not need one) and must be 0600 when present.
type Config struct {
	BaseURL        string `json:"base_url"`
	Model          string `json:"model"`
	KeyFile        string `json:"key_file,omitempty"`
	MaxInputBytes  int    `json:"max_input_bytes,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty"`
}

// Gateway is safe for concurrent use. Secrets overrides the known-secret
// source (tests); nil reads SecretSources.
type Gateway struct {
	ConfigPath  string
	JournalPath string
	HTTP        *http.Client
	Secrets     func() []string
	mu          sync.Mutex
}

func (g *Gateway) secrets() []string {
	if g.Secrets != nil {
		return g.Secrets()
	}
	return knownSecrets()
}

var ErrUnavailable = errors.New("LLM_UNAVAILABLE")

// Send is one journal line; the text itself is never written.
type Send struct {
	At         string   `json:"at"`
	Host       string   `json:"host"`
	Model      string   `json:"model"`
	Purpose    string   `json:"purpose"`
	Bytes      int      `json:"bytes"`
	SHA256     string   `json:"sha256"`
	Allowed    bool     `json:"allowed"`
	Reasons    []string `json:"reasons,omitempty"`
	Redactions int      `json:"redactions"`
	Status     string   `json:"status"`
	MS         int64    `json:"ms"`
}

func (g *Gateway) config() (Config, error) {
	path := g.ConfigPath
	if path == "" {
		path = DefaultConfigPath
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("%w: no %s (base_url, model)", ErrUnavailable, path)
	}
	var c Config
	if err := json.Unmarshal(raw, &c); err != nil {
		return c, fmt.Errorf("%w: %s: %v", ErrUnavailable, path, err)
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || c.Model == "" {
		return c, fmt.Errorf("%w: base_url must be http(s)://host[/v1], model required", ErrUnavailable)
	}
	if c.MaxInputBytes <= 0 || c.MaxInputBytes > 256<<10 {
		c.MaxInputBytes = 64 << 10
	}
	if c.TimeoutSeconds <= 0 || c.TimeoutSeconds > 120 {
		c.TimeoutSeconds = 60
	}
	return c, nil
}

func (c Config) key() (string, error) {
	if c.KeyFile == "" {
		return "", nil
	}
	info, err := os.Stat(c.KeyFile)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("%w: key_file must be a private regular file", ErrUnavailable)
	}
	raw, err := os.ReadFile(c.KeyFile)
	return strings.TrimSpace(string(raw)), err
}

// Ask sends system+user after Filter and returns the model's reply.
// purpose names the caller for the journal (code_run, night_review...).
// model overrides the configured one (quorum: several models, one question); "" keeps it.
func (g *Gateway) Ask(ctx context.Context, purpose, system, user string, model ...string) (string, error) {
	c, err := g.config()
	if err != nil {
		return "", err
	}
	if len(model) == 1 && model[0] != "" {
		if len(model[0]) > 128 || strings.ContainsAny(model[0], " \n\t\"") {
			return "", errors.New("invalid model name")
		}
		c.Model = model[0]
	}
	text := system + "\n\n" + user
	sum := sha256.Sum256([]byte(text))
	rec := Send{At: time.Now().UTC().Format(time.RFC3339), Model: c.Model, Purpose: purpose, Bytes: len(text), SHA256: hex.EncodeToString(sum[:8])}
	if u, err := url.Parse(c.BaseURL); err == nil {
		rec.Host = u.Host
	}
	start := time.Now()
	defer func() { rec.MS = time.Since(start).Milliseconds(); g.journal(rec) }()
	if len(text) > c.MaxInputBytes {
		rec.Status = "TOO_BIG"
		return "", fmt.Errorf("LIMIT: %d bytes > %d; summarise in the script first", len(text), c.MaxInputBytes)
	}
	vs, vu := Filter(system), Filter(user)
	rec.Allowed, rec.Redactions = vs.Allowed && vu.Allowed, vs.Redactions+vu.Redactions
	rec.Reasons = append(vs.Reasons, vu.Reasons...)
	if leaksKnown(text, g.secrets()) {
		rec.Allowed, rec.Reasons = false, append(rec.Reasons, "known_secret")
	}
	if !rec.Allowed {
		rec.Status = "REFUSED"
		return "", fmt.Errorf("EGRESS_REFUSED: text looks like it holds secrets (%s); nothing was sent", strings.Join(rec.Reasons, ","))
	}
	key, err := c.key()
	if err != nil {
		rec.Status = "NO_KEY"
		return "", err
	}
	body, _ := json.Marshal(map[string]any{
		"model": c.Model,
		"messages": []map[string]string{
			{"role": "system", "content": vs.Text},
			{"role": "user", "content": vu.Text},
		},
		"temperature": 0.2,
	})
	ctx, cancel := context.WithTimeout(ctx, time.Duration(c.TimeoutSeconds)*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		rec.Status = "BAD_REQUEST"
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	client := g.HTTP
	if client == nil {
		client = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	resp, err := client.Do(req)
	if err != nil {
		rec.Status = "NETWORK"
		return "", fmt.Errorf("LLM request failed: %v", errors.Unwrap(err))
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxReply))
	rec.Status = fmt.Sprint(resp.StatusCode)
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("LLM status %d", resp.StatusCode)
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(data, &out) != nil || len(out.Choices) == 0 {
		rec.Status = "BAD_REPLY"
		return "", errors.New("LLM reply has no choices")
	}
	return out.Choices[0].Message.Content, nil
}

func (g *Gateway) journal(rec Send) {
	if g.JournalPath == "" {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	_ = os.MkdirAll(filepath.Dir(g.JournalPath), 0o700)
	if info, err := os.Stat(g.JournalPath); err == nil && info.Size() > 4<<20 {
		_ = os.Rename(g.JournalPath, g.JournalPath+".1")
	}
	f, err := os.OpenFile(g.JournalPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	line, _ := json.Marshal(rec)
	_, _ = f.Write(append(line, '\n'))
}
