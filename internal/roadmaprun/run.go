// Package roadmaprun drives a project through its ROADMAP without a chat: it
// takes the next open item, hands it to a coding agent (Codex CLI) with the
// MCPshka operating rules, then asks MCPshka's own phase_gate for the verdict.
// It stops on the owner's terms: a real blocker, a repeated failure, agent
// quota, the time budget or the phase count. The journal is the morning report.
package roadmaprun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpshka/internal/roadmapnext"
)

// StateDir holds one journal per run, readable by the MCPshka service.
const StateDir = "/var/lib/mcpshka/roadmap-runs"

var stateDir = StateDir

type Phase struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
	Attempts   int       `json:"attempts"`
	Verdict    string    `json:"verdict,omitempty"` // PASS, BLOCKED, ERROR
	Head       string    `json:"head,omitempty"`
	Note       string    `json:"note,omitempty"`
}

type Journal struct {
	ID         string    `json:"id"`
	Path       string    `json:"path"`
	Roadmap    string    `json:"roadmap"`
	StartedAt  time.Time `json:"started_at"`
	Deadline   time.Time `json:"deadline"`
	MaxPhases  int       `json:"max_phases"`
	State      string    `json:"state"` // running, done, stopped
	StopReason string    `json:"stop_reason,omitempty"`
	Phases     []Phase   `json:"phases"`
	UpdatedAt  time.Time `json:"updated_at"`
}

type Config struct {
	ID        string
	Path      string        // repository (may be a worktree)
	Roadmap   string        // ROADMAP.md, defaults to the main checkout's
	MaxPhases int           // stop after this many PASS phases
	Budget    time.Duration // whole-run time budget
	PhaseMax  time.Duration // one agent attempt
	Agent     Agent
	Gate      Gate
	Now       func() time.Time
}

// Agent implements one phase and returns its transcript tail.
type Agent func(ctx context.Context, dir, prompt string) (string, error)

// Gate returns MCPshka's phase_gate verdict and next action.
type Gate func(ctx context.Context, path, phase string) (verdict, head, next string, err error)

// ErrQuota marks an agent that hit its usage limit: stop, resume later.
var ErrQuota = errors.New("agent usage limit reached")

var blockedLine = regexp.MustCompile(`(?m)^BLOCKED:\s*(.+)$`)

func (c Config) save(j *Journal) error {
	j.UpdatedAt = c.Now().UTC()
	raw, err := json.MarshalIndent(j, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0750); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(stateDir, 994, 994) // the MCPshka service reads journals
	}
	tmp := filepath.Join(stateDir, j.ID+".json.tmp")
	if err := os.WriteFile(tmp, raw, 0640); err != nil {
		return err
	}
	if os.Geteuid() == 0 {
		_ = os.Chown(tmp, 994, 994)
	}
	return os.Rename(tmp, filepath.Join(stateDir, j.ID+".json"))
}

// Prompt is everything a fresh agent needs for one phase; no prior context.
func Prompt(path string, it roadmapnext.Item, rules, blocker string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Ты исполнитель MCPshka. Проект: %s. Задача — довести до PASS одну фазу roadmap: %s (%s).\n\n", path, it.ID, it.Title)
	b.WriteString("Открытые пункты фазы:\n")
	for _, o := range it.Open {
		fmt.Fprintf(&b, "- %s\n", o)
	}
	if it.Acceptance != "" {
		fmt.Fprintf(&b, "Критерий готовности: %s\n", it.Acceptance)
	}
	if blocker != "" {
		fmt.Fprintf(&b, "\nПрошлая попытка остановилась так: %s\nУстрани это и продолжай.\n", blocker)
	}
	b.WriteString(`
Порядок (инструменты MCPshka подключены): project_lease_acquire (сохрани ключ и токен) → реализация минимальными изменениями с тестами → коммит → project_test path=<проект> без timeout_seconds → job_wait до конца → при падении исправь и повтори → phase_gate path=<проект> phase=` + it.ID + ` → при PASS отметь пункты фазы [x] в ROADMAP проекта и закоммить → project_lease_release.
Не останавливайся ради отчётов. Не трогай прод и чужие файлы вне задачи. Защиту MCPshka не обходи.
Последней строкой ответа выведи ровно одно: "PHASE_DONE ` + it.ID + `" или "BLOCKED: <настоящая причина>" (Face ID/подтверждение владельца, недоступный внешний сервис, повторный провал после исправления).

Правила MCPshka:
`)
	b.WriteString(rules)
	return b.String()
}

// Run executes phases until a stop condition and returns the final journal.
func Run(ctx context.Context, c Config, rules string) (*Journal, error) {
	if c.Now == nil {
		c.Now = time.Now
	}
	if c.PhaseMax <= 0 {
		c.PhaseMax = 2 * time.Hour
	}
	j := &Journal{ID: c.ID, Path: c.Path, Roadmap: c.Roadmap, StartedAt: c.Now().UTC(), Deadline: c.Now().Add(c.Budget).UTC(), MaxPhases: c.MaxPhases, State: "running"}
	stop := func(reason string) (*Journal, error) {
		j.State, j.StopReason = "stopped", reason
		return j, c.save(j)
	}
	if err := c.save(j); err != nil {
		return j, err
	}
	passed := 0
	for {
		if passed >= c.MaxPhases {
			j.State, j.StopReason = "done", fmt.Sprintf("выполнено %d фаз — лимит прогона", passed)
			return j, c.save(j)
		}
		if !c.Now().Before(j.Deadline) {
			return stop("исчерпан бюджет времени прогона")
		}
		raw, err := os.ReadFile(c.Roadmap)
		if err != nil {
			return stop("ROADMAP недоступен: " + err.Error())
		}
		it, err := roadmapnext.Next(string(raw))
		if err != nil {
			j.State, j.StopReason = "done", "в roadmap нет открытых пунктов"
			return j, c.save(j)
		}
		if n := len(j.Phases); n > 0 && j.Phases[n-1].ID == it.ID && j.Phases[n-1].Verdict == "PASS" {
			return stop(it.ID + " прошла гейт, но осталась открытой в ROADMAP — агент не отметил пункты")
		}
		ph := Phase{ID: it.ID, Title: it.Title, StartedAt: c.Now().UTC()}
		blocker := ""
		for ph.Attempts < 2 {
			ph.Attempts++
			j.Phases = append(j.Phases[:len(j.Phases):len(j.Phases)], ph)
			_ = c.save(j)
			j.Phases = j.Phases[:len(j.Phases)-1]
			left := time.Until(j.Deadline)
			if left > c.PhaseMax {
				left = c.PhaseMax
			}
			actx, cancel := context.WithTimeout(ctx, left)
			tail, aerr := c.Agent(actx, c.Path, Prompt(c.Path, it, rules, blocker))
			cancel()
			if errors.Is(aerr, ErrQuota) {
				ph.Verdict, ph.Note, ph.FinishedAt = "ERROR", "лимит агента", c.Now().UTC()
				j.Phases = append(j.Phases, ph)
				return stop("исчерпан лимит Codex — продолжить после сброса тем же roadmap_run")
			}
			verdict, head, next, gerr := c.Gate(ctx, c.Path, it.ID)
			ph.Head = head
			switch {
			case gerr == nil && verdict == "PASS":
				ph.Verdict, ph.Note = "PASS", "phase_gate PASS"
			case gerr != nil:
				ph.Verdict, ph.Note = "ERROR", "phase_gate: "+gerr.Error()
			default:
				ph.Verdict, ph.Note = "BLOCKED", next
			}
			if m := blockedLine.FindStringSubmatch(tail); m != nil && ph.Verdict != "PASS" {
				ph.Note = "агент: " + strings.TrimSpace(m[1]) + "; гейт: " + ph.Note
			}
			if aerr != nil && ph.Verdict != "PASS" {
				ph.Note += "; агент завершился: " + aerr.Error()
			}
			if ph.Verdict == "PASS" {
				break
			}
			blocker = ph.Note
		}
		ph.FinishedAt = c.Now().UTC()
		j.Phases = append(j.Phases, ph)
		if ph.Verdict != "PASS" {
			return stop(ph.ID + " не прошла после двух попыток: " + ph.Note)
		}
		passed++
		if err := c.save(j); err != nil {
			return j, err
		}
	}
}

// CodexAgent runs one non-interactive Codex CLI session in dir.
func CodexAgent(report string) Agent {
	return func(ctx context.Context, dir, prompt string) (string, error) {
		cmd := exec.CommandContext(ctx, "codex", "exec", "-s", "danger-full-access", "-c", "model_reasoning_effort=medium", "-C", dir, "-o", report, prompt)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		cmd.Stdin = nil
		err := cmd.Run()
		tail := out.String()
		if len(tail) > 64<<10 {
			tail = tail[len(tail)-64<<10:]
		}
		if last, rerr := os.ReadFile(report); rerr == nil {
			tail += "\n" + string(last)
		}
		if strings.Contains(tail, "usage limit") {
			return tail, ErrQuota
		}
		return tail, err
	}
}

// HTTPGate asks the local MCPshka for phase_gate over MCP streamable HTTP.
func HTTPGate(url, auth string) Gate {
	return func(ctx context.Context, path, phase string) (string, string, string, error) {
		var res struct {
			Verdict    string `json:"verdict"`
			Head       string `json:"head"`
			NextAction string `json:"next_action"`
		}
		err := callTool(ctx, url, auth, "phase_gate", map[string]any{"path": path, "phase": phase}, &res)
		return res.Verdict, res.Head, res.NextAction, err
	}
}

func callTool(ctx context.Context, url, auth, name string, args map[string]any, out any) error {
	sid := ""
	post := func(body any) ([]byte, error) {
		raw, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(raw))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("Authorization", auth)
		if sid != "" {
			req.Header.Set("Mcp-Session-Id", sid)
		}
		resp, err := (&http.Client{Timeout: 3 * time.Minute}).Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if s := resp.Header.Get("Mcp-Session-Id"); s != "" {
			sid = s
		}
		body2, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if err != nil {
			return nil, err
		}
		text := strings.TrimSpace(string(body2))
		if strings.HasPrefix(text, "event:") || strings.HasPrefix(text, "data:") {
			var data []string
			for _, l := range strings.Split(text, "\n") {
				if strings.HasPrefix(l, "data:") {
					data = append(data, strings.TrimPrefix(l, "data:"))
				}
			}
			text = strings.Join(data, "\n")
		}
		return []byte(text), nil
	}
	if _, err := post(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "mcpshka-roadmap-run", "version": "1"}}}); err != nil {
		return err
	}
	if _, err := post(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		return err
	}
	raw, err := post(map[string]any{"jsonrpc": "2.0", "id": 2, "method": "tools/call", "params": map[string]any{"name": name, "arguments": args}})
	if err != nil {
		return err
	}
	var rpc struct {
		Result struct {
			IsError           bool            `json:"isError"`
			StructuredContent json.RawMessage `json:"structuredContent"`
			Content           []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(raw, &rpc); err != nil {
		return err
	}
	if rpc.Error != nil {
		return errors.New(rpc.Error.Message)
	}
	if rpc.Result.IsError {
		msg := ""
		for _, c := range rpc.Result.Content {
			msg += c.Text
		}
		return errors.New(msg)
	}
	return json.Unmarshal(rpc.Result.StructuredContent, out)
}

// MainRoadmap returns the ROADMAP.md of a repository's main checkout: the
// worktree's own file when present, else the one next to the common Git dir
// (LANE keeps its ROADMAP untracked in the main checkout only).
func MainRoadmap(path string) string {
	own := filepath.Join(path, "ROADMAP.md")
	if _, err := os.Stat(own); err == nil {
		return own
	}
	raw, err := os.ReadFile(filepath.Join(path, ".git"))
	if err != nil {
		return own
	}
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(string(raw)), "gitdir: ")
	if !ok {
		return own
	}
	common := filepath.Clean(filepath.Join(gitdir, "..", ".."))
	return filepath.Join(filepath.Dir(common), "ROADMAP.md")
}
