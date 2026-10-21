package roadmaprun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/agents"
)

func withStateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	saved := stateDir
	stateDir = dir
	t.Cleanup(func() { stateDir = saved })
	return dir
}

func TestRunClosesPhasesUntilLimitAndJournals(t *testing.T) {
	state := withStateDir(t)
	roadmap := filepath.Join(t.TempDir(), "ROADMAP.md")
	write := func(s string) {
		if err := os.WriteFile(roadmap, []byte(s), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("## P03 — exec\n- [ ] a\n## P04 — schema\n- [ ] b\n## P05 — x\n- [ ] c\n")
	var prompts []string
	agent := func(ctx context.Context, name, dir, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		raw, _ := os.ReadFile(roadmap)
		// The agent closes the phase it was given.
		for _, id := range []string{"P03", "P04", "P05"} {
			if strings.Contains(prompt, "фазу roadmap: "+id) {
				write(strings.Replace(string(raw), "## "+id+" — ", "## "+id+" — ", 1))
				lines := strings.Split(string(raw), "\n")
				for i, l := range lines {
					if strings.HasPrefix(l, "## "+id) && i+1 < len(lines) {
						lines[i+1] = strings.Replace(lines[i+1], "[ ]", "[x]", 1)
					}
				}
				write(strings.Join(lines, "\n"))
			}
		}
		return "PHASE_DONE", nil
	}
	gate := func(ctx context.Context, path, phase string) (string, string, string, error) {
		return "PASS", strings.Repeat("a", 40), "proceed", nil
	}
	j, err := Run(context.Background(), Config{ID: "r1", Path: "/root/repos/diag", Roadmap: roadmap, MaxPhases: 2, Budget: time.Hour, RunAgent: agent, Gate: gate}, "rules")
	if err != nil || j.State != "done" || len(j.Phases) != 2 || j.Phases[0].ID != "P03" || j.Phases[1].ID != "P04" {
		t.Fatalf("run: %+v %v", j, err)
	}
	if !strings.Contains(prompts[0], "phase_gate path=<проект> phase=P03") || !strings.Contains(prompts[0], "rules") {
		t.Fatal("prompt lacks gate step or rules", prompts[0])
	}
	raw, err := os.ReadFile(filepath.Join(state, "r1.json"))
	var saved Journal
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved.State != "done" {
		t.Fatal("journal not persisted", err)
	}
}

func TestRunStopsOnRepeatedBlockAndQuota(t *testing.T) {
	withStateDir(t)
	roadmap := filepath.Join(t.TempDir(), "ROADMAP.md")
	if err := os.WriteFile(roadmap, []byte("## P07 — hard\n- [ ] x\n"), 0644); err != nil {
		t.Fatal(err)
	}
	calls := 0
	agent := func(ctx context.Context, name, dir, prompt string) (string, error) {
		calls++
		if calls == 2 && !strings.Contains(prompt, "Прошлая попытка") {
			t.Fatal("retry did not carry the blocker")
		}
		return "BLOCKED: нужен Face ID", nil
	}
	gate := func(ctx context.Context, path, phase string) (string, string, string, error) {
		return "BLOCKED", "", "sealed_test: missing", nil
	}
	j, _ := Run(context.Background(), Config{ID: "r2", Path: "/p", Roadmap: roadmap, MaxPhases: 5, Budget: time.Hour, RunAgent: agent, Gate: gate}, "")
	if j.State != "stopped" || calls != 2 || !strings.Contains(j.StopReason, "P07") || !strings.Contains(j.Phases[0].Note, "Face ID") {
		t.Fatalf("blocked run: %+v calls=%d", j, calls)
	}
	quota := func(ctx context.Context, name, dir, prompt string) (string, error) {
		return "usage limit", &agents.QuotaError{Agent: name, Reset: time.Now().Add(48 * time.Hour)}
	}
	j, _ = Run(context.Background(), Config{ID: "r3", Path: "/p", Roadmap: roadmap, MaxPhases: 5, Budget: time.Hour, RunAgent: quota, Gate: gate}, "")
	if j.State != "stopped" || !strings.Contains(j.StopReason, "лимит") {
		t.Fatalf("quota run: %+v", j)
	}
}

func TestRunSwitchesAgentOnQuotaAndWaitsWhenAllOut(t *testing.T) {
	withStateDir(t)
	roadmap := filepath.Join(t.TempDir(), "ROADMAP.md")
	if err := os.WriteFile(roadmap, []byte("## P09 — x\n- [ ] a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 21, 21, 0, 0, 0, time.UTC)
	var used []string
	run := func(ctx context.Context, name, dir, prompt string) (string, error) {
		used = append(used, name)
		if name == agents.Codex {
			return "", &agents.QuotaError{Agent: name, Reset: now.Add(time.Hour)}
		}
		_ = os.WriteFile(roadmap, []byte("## P09 — x\n- [x] a\n"), 0644)
		return "PHASE_DONE P09", nil
	}
	gate := func(ctx context.Context, path, phase string) (string, string, string, error) {
		return "PASS", "h", "", nil
	}
	j, _ := Run(context.Background(), Config{ID: "r4", Path: "/p", Roadmap: roadmap, MaxPhases: 1, Budget: 4 * time.Hour, RunAgent: run, Gate: gate, Now: func() time.Time { return now }}, "")
	if j.State != "done" || strings.Join(used, ",") != "codex,claude" || j.Phases[0].Agent != agents.Claude {
		t.Fatalf("switch: %+v used=%v", j, used)
	}
	// Both out: wait for the earliest reset, then continue.
	if err := os.WriteFile(roadmap, []byte("## P10 — y\n- [ ] b\n"), 0644); err != nil {
		t.Fatal(err)
	}
	slept := time.Duration(0)
	calls := 0
	run2 := func(ctx context.Context, name, dir, prompt string) (string, error) {
		calls++
		if calls <= 2 {
			return "", &agents.QuotaError{Agent: name, Reset: now.Add(30 * time.Minute)}
		}
		_ = os.WriteFile(roadmap, []byte("## P10 — y\n- [x] b\n"), 0644)
		return "", nil
	}
	sleep := func(ctx context.Context, d time.Duration) error { slept += d; now = now.Add(d); return nil }
	j, _ = Run(context.Background(), Config{ID: "r5", Path: "/p", Roadmap: roadmap, MaxPhases: 1, Budget: 4 * time.Hour, RunAgent: run2, Gate: gate, Now: func() time.Time { return now }, Sleep: sleep}, "")
	if j.State != "done" || slept < 30*time.Minute {
		t.Fatalf("wait: %+v slept=%v", j, slept)
	}
}

type fakeLease struct {
	acquired, released int
	owner              string
	fail               bool
}

func (f *fakeLease) Acquire(ctx context.Context, path, owner, key string) (string, error) {
	if f.fail {
		return "", context.DeadlineExceeded
	}
	f.acquired++
	f.owner = owner
	return "tok-123", nil
}
func (f *fakeLease) Heartbeat(ctx context.Context, path, token, key string) error { return nil }
func (f *fakeLease) Release(ctx context.Context, path, token, key string) error {
	f.released++
	return nil
}

func TestRunnerHoldsAndLendsTheLease(t *testing.T) {
	withStateDir(t)
	roadmap := filepath.Join(t.TempDir(), "ROADMAP.md")
	if err := os.WriteFile(roadmap, []byte("## P11 — z\n- [ ] a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	var prompt string
	run := func(ctx context.Context, name, dir, p string) (string, error) {
		prompt = p
		_ = os.WriteFile(roadmap, []byte("## P11 — z\n- [x] a\n"), 0644)
		return "", nil
	}
	gate := func(ctx context.Context, path, phase string) (string, string, string, error) {
		return "PASS", "h", "", nil
	}
	lease := &fakeLease{}
	j, _ := Run(context.Background(), Config{ID: "r6", Path: "/p", Roadmap: roadmap, MaxPhases: 1, Budget: time.Hour, RunAgent: run, Gate: gate, Lease: lease}, "")
	if j.State != "done" || lease.acquired != 1 || lease.released != 1 || lease.owner != "roadmap-run:r6" {
		t.Fatalf("lease not held for the run: %+v %+v", j, lease)
	}
	if !strings.Contains(prompt, "lease_token=tok-123") || !strings.Contains(prompt, "НЕ вызывай project_lease_acquire") {
		t.Fatal("agent not given the runner's lease", prompt)
	}
	if err := os.WriteFile(roadmap, []byte("## P12 — z\n- [ ] a\n"), 0644); err != nil {
		t.Fatal(err)
	}
	j, _ = Run(context.Background(), Config{ID: "r7", Path: "/p", Roadmap: roadmap, MaxPhases: 1, Budget: time.Hour, RunAgent: run, Gate: gate, Lease: &fakeLease{fail: true}}, "")
	if j.State != "stopped" || !strings.Contains(j.StopReason, "lease") {
		t.Fatalf("busy lease not reported: %+v", j)
	}
}
