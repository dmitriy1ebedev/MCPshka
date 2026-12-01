package agents

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"mcpshka/internal/heavyqueue"
)

func TestTaskRunnerPassesEffortToCodex(t *testing.T) {
	oldDir, oldQueue := taskDir, taskHeavyQueue
	t.Cleanup(func() { taskDir, taskHeavyQueue = oldDir, oldQueue })
	taskDir = t.TempDir()
	taskHeavyQueue = heavyqueue.Queue{Dir: t.TempDir(), Poll: time.Millisecond, Ready: func() (bool, string) { return true, "" }}

	for i, effort := range []string{"", "low", "medium", "high"} {
		id := "0123456789abcde" + string(rune('0'+i))
		if err := os.WriteFile(filepath.Join(taskDir, id+".prompt"), []byte("task"), 0600); err != nil {
			t.Fatal(err)
		}
		selection, want := Codex, defaultEffort
		if effort != "" {
			selection, want = Codex+":"+effort, effort
		}
		got, err := RunTaskRunner(context.Background(), id, selection, "/root/repos/example", func(ctx context.Context, agent, path, prompt, report string) (string, error) {
			cmd, err := Command(ctx, agent, path, prompt, report)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(cmd.Args, "model_reasoning_effort="+want) {
				t.Fatal(cmd.Args)
			}
			return "", nil
		})
		if err != nil || got.Agent != Codex || got.State != "done" {
			t.Fatal(got, err)
		}
	}
	for _, selection := range []string{"codex:", "codex:xhigh", "codex:low:high", "claude:low"} {
		if _, err := RunTaskRunner(context.Background(), "0123456789abcdef", selection, "/root/repos/example", nil); err == nil {
			t.Errorf("accepted %q", selection)
		}
	}
}
