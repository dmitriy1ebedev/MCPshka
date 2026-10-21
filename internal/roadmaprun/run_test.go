package roadmaprun

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
	agent := func(ctx context.Context, dir, prompt string) (string, error) {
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
	j, err := Run(context.Background(), Config{ID: "r1", Path: "/root/repos/diag", Roadmap: roadmap, MaxPhases: 2, Budget: time.Hour, Agent: agent, Gate: gate}, "rules")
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
	agent := func(ctx context.Context, dir, prompt string) (string, error) {
		calls++
		if calls == 2 && !strings.Contains(prompt, "Прошлая попытка") {
			t.Fatal("retry did not carry the blocker")
		}
		return "BLOCKED: нужен Face ID", nil
	}
	gate := func(ctx context.Context, path, phase string) (string, string, string, error) {
		return "BLOCKED", "", "sealed_test: missing", nil
	}
	j, _ := Run(context.Background(), Config{ID: "r2", Path: "/p", Roadmap: roadmap, MaxPhases: 5, Budget: time.Hour, Agent: agent, Gate: gate}, "")
	if j.State != "stopped" || calls != 2 || !strings.Contains(j.StopReason, "P07") || !strings.Contains(j.Phases[0].Note, "Face ID") {
		t.Fatalf("blocked run: %+v calls=%d", j, calls)
	}
	quota := func(ctx context.Context, dir, prompt string) (string, error) { return "usage limit", ErrQuota }
	j, _ = Run(context.Background(), Config{ID: "r3", Path: "/p", Roadmap: roadmap, MaxPhases: 5, Budget: time.Hour, Agent: quota, Gate: gate}, "")
	if j.State != "stopped" || !strings.Contains(j.StopReason, "лимит") {
		t.Fatalf("quota run: %+v", j)
	}
}
