// Package roadmaprun drives a project through its ROADMAP without a chat: it
// takes the next open item, hands it to a coding agent (Codex CLI) with the
// MCPshka operating rules, then asks MCPshka's own phase_gate for the verdict.
// It stops on the owner's terms: a real blocker, a repeated failure, agent
// quota without a usable reset, the time budget or the phase count.
// The journal is the morning report.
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
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpshka/internal/agents"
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
	Agent      string    `json:"agent,omitempty"`
	Note       string    `json:"note,omitempty"`
	QuotaWaits []string  `json:"quota_waits,omitempty"`
}

type Journal struct {
	ID         string    `json:"id"`
	Path       string    `json:"path"`
	Roadmap    string    `json:"roadmap"`
	StartedAt  time.Time `json:"started_at"`
	Deadline   time.Time `json:"deadline"`
	MaxPhases  int       `json:"max_phases"`
	State      string    `json:"state"` // running, done, stopped, interrupted (read side)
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
	// Agents are tried in order; one that hits its usage limit is skipped
	// until its reset, and the run waits only when all are exhausted.
	Agents   []string
	RunAgent func(ctx context.Context, agent, dir, prompt string) (string, error)
	Sleep    func(ctx context.Context, d time.Duration) error
	Gate     Gate
	// Lease is held by the runner for the whole run and lent to every agent:
	// an agent that dies (usage limit) can no longer strand the project.
	Lease Lease
	Now   func() time.Time
}

// Gate returns MCPshka's phase_gate verdict and next action.
type Gate func(ctx context.Context, path, phase string) (verdict, head, next string, err error)

// Lease is the project's single-writer lease as the runner uses it.
type Lease interface {
	Acquire(ctx context.Context, path, owner, key string) (token string, err error)
	Heartbeat(ctx context.Context, path, token, key string) error
	Release(ctx context.Context, path, token, key string) error
}

var blockedLine = regexp.MustCompile(`(?m)^BLOCKED:\s*(.+)$`)

// MarkInterrupted reports a run whose runner the host reboot killed: the
// journal still says running but was last written before boot.
func MarkInterrupted(j Journal, boot time.Time) Journal {
	if boot.IsZero() || j.State != "running" || !j.UpdatedAt.Before(boot) {
		return j
	}
	j.State = "interrupted"
	j.StopReason = "хост перезагружен во время прогона; запусти roadmap_run снова — он продолжит со следующего незакрытого пункта (незакоммиченную работу агент увидит в git status)"
	return j
}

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
func Prompt(path string, it roadmapnext.Item, rules, blocker, token string) string {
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
Lease проекта уже держит ночной драйвер MCPshka: lease_token=` + token + ` — передавай его в fs_write/fs_patch/exec_start/project_test/project_git_unlock. НЕ вызывай project_lease_acquire и project_lease_release.
Порядок (инструменты MCPshka подключены): реализация минимальными изменениями с тестами → коммит (если git пишет про index.lock — project_git_unlock) → project_test path=<проект> без timeout_seconds → job_wait до конца → при падении исправь и повтори → phase_gate path=<проект> phase=` + it.ID + ` → при PASS отметь пункты фазы [x] в ROADMAP проекта и закоммить.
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
	if len(c.Agents) == 0 {
		c.Agents = agents.Known
	}
	if c.Sleep == nil {
		c.Sleep = func(ctx context.Context, d time.Duration) error {
			t := time.NewTimer(d)
			defer t.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-t.C:
				return nil
			}
		}
	}
	exhausted := map[string]time.Time{}
	pick := func() (string, time.Time) {
		var earliest time.Time
		for _, a := range c.Agents {
			reset, out := exhausted[a]
			if !out || (!reset.IsZero() && !c.Now().Before(reset)) {
				return a, time.Time{}
			}
			if !reset.IsZero() && (earliest.IsZero() || reset.Before(earliest)) {
				earliest = reset
			}
		}
		return "", earliest
	}
	j := &Journal{ID: c.ID, Path: c.Path, Roadmap: c.Roadmap, StartedAt: c.Now().UTC(), Deadline: c.Now().Add(c.Budget).UTC(), MaxPhases: c.MaxPhases, State: "running"}
	stop := func(reason string) (*Journal, error) {
		j.State, j.StopReason = "stopped", reason
		return j, c.save(j)
	}
	if err := c.save(j); err != nil {
		return j, err
	}
	token := ""
	if c.Lease != nil {
		var err error
		token, err = c.Lease.Acquire(ctx, c.Path, "roadmap-run:"+c.ID, "roadmap-run-"+c.ID+"-acquire")
		if err != nil {
			return stop("lease проекта занят или недоступен: " + err.Error())
		}
		beat, stopBeat := context.WithCancel(ctx)
		defer func() {
			stopBeat()
			_ = c.Lease.Release(context.Background(), c.Path, token, "roadmap-run-"+c.ID+"-release")
		}()
		go func() {
			for n := 1; ; n++ {
				select {
				case <-beat.Done():
					return
				case <-time.After(time.Minute):
					_ = c.Lease.Heartbeat(beat, c.Path, token, fmt.Sprintf("roadmap-run-%s-beat-%d", c.ID, n))
				}
			}
		}()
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
		j.Phases = append(j.Phases, Phase{ID: it.ID, Title: it.Title, StartedAt: c.Now().UTC()})
		ph := &j.Phases[len(j.Phases)-1]
		stopPhase := func(reason string) (*Journal, error) {
			ph.Verdict, ph.Note, ph.FinishedAt = "ERROR", reason, c.Now().UTC()
			return stop(reason)
		}
		blocker := ""
		for ph.Attempts < 2 {
			if ctx.Err() != nil {
				return stopPhase("прогон прерван: " + ctx.Err().Error())
			}
			if !c.Now().Before(j.Deadline) {
				return stopPhase("исчерпан бюджет времени прогона")
			}
			agent, wait := pick()
			if agent == "" {
				if wait.IsZero() {
					return stopPhase("лимиты всех агентов исчерпаны; время сброса неизвестно")
				}
				if !wait.Before(j.Deadline) {
					return stopPhase("лимиты всех агентов исчерпаны; сброс с запасом 1 мин позже или на границе бюджета прогона: " + wait.Format(time.RFC3339))
				}
				ph.Note = "ждём до " + wait.Format(time.RFC3339) + " (сброс лимита агента + 1 мин)"
				ph.QuotaWaits = append(ph.QuotaWaits, ph.Note)
				if err := c.save(j); err != nil {
					return j, err
				}
				if err := c.Sleep(ctx, wait.Sub(c.Now())); err != nil {
					return stopPhase("прогон прерван во время ожидания сброса лимита: " + err.Error())
				}
				continue
			}
			left := j.Deadline.Sub(c.Now())
			if left > c.PhaseMax {
				left = c.PhaseMax
			}
			ph.Agent = agent
			ph.Attempts++
			if err := c.save(j); err != nil {
				return j, err
			}
			actx, cancel := context.WithTimeout(ctx, left)
			tail, aerr := c.RunAgent(actx, agent, c.Path, Prompt(c.Path, it, rules, blocker, token))
			cancel()
			if q, ok := agents.IsQuota(aerr); ok {
				reset := q.Reset
				if !reset.IsZero() {
					reset = reset.Add(time.Minute)
					// A stale reset must not cause a tight loop of quota retries.
					if !reset.After(c.Now()) {
						reset = time.Time{}
					}
				}
				exhausted[agent] = reset
				ph.Attempts-- // a limit is not an attempt at the phase
				continue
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
		if ph.Verdict != "PASS" {
			return stop(ph.ID + " не прошла после двух попыток: " + ph.Note)
		}
		passed++
		if err := c.save(j); err != nil {
			return j, err
		}
	}
}

// AgentRunner runs agents through internal/agents, one report per agent.
func AgentRunner(reportPrefix string) func(ctx context.Context, agent, dir, prompt string) (string, error) {
	return func(ctx context.Context, agent, dir, prompt string) (string, error) {
		return agents.Run(ctx, agent, dir, prompt, reportPrefix+"."+agent+".md")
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

// HTTPLease drives the project lease through the local MCPshka tools.
type HTTPLease struct{ URL, Auth string }

func (l HTTPLease) Acquire(ctx context.Context, path, owner, key string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	err := callTool(ctx, l.URL, l.Auth, "project_lease_acquire", map[string]any{"path": path, "owner": owner, "idempotency_key": key}, &out)
	return out.Token, err
}

func (l HTTPLease) Heartbeat(ctx context.Context, path, token, key string) error {
	var out map[string]any
	return callTool(ctx, l.URL, l.Auth, "project_lease_heartbeat", map[string]any{"path": path, "token": token, "idempotency_key": key}, &out)
}

func (l HTTPLease) Release(ctx context.Context, path, token, key string) error {
	var out map[string]any
	return callTool(ctx, l.URL, l.Auth, "project_lease_release", map[string]any{"path": path, "token": token, "idempotency_key": key}, &out)
}
