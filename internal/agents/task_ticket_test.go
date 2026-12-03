package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mcpshka/internal/heavyqueue"
)

// R6: a running agent task no longer holds the host heavy queue.
func TestRunningAgentReleasesHeavyTicket(t *testing.T) {
	previous, prevDir := taskHeavyQueue, taskDir
	defer func() { taskHeavyQueue, taskDir = previous, prevDir }()
	taskHeavyQueue = heavyqueue.Queue{Dir: t.TempDir(), Poll: time.Millisecond, Ready: func() (bool, string) { return true, "" }}
	taskDir = t.TempDir()
	id := "00112233445566aa"
	if err := os.WriteFile(filepath.Join(taskDir, id+".prompt"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(context.Context, string, string, string, string) (string, error) {
		entries, _ := os.ReadDir(taskHeavyQueue.Dir)
		for _, e := range entries {
			if filepath.Ext(e.Name()) != ".lock" && e.Name() != "queue.lock" {
				t.Errorf("ticket still held while the agent runs: %s", e.Name())
			}
		}
		other, err := taskHeavyQueue.Enqueue("owner-test")
		if err != nil {
			t.Fatal(err)
		}
		defer other.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if err := other.Wait(ctx, func(heavyqueue.Status) {}); err != nil {
			t.Errorf("owner job waits behind a running agent: %v", err)
		}
		return "ok", nil
	}
	if got, err := RunTask(context.Background(), id, Codex, "/root/repos/diag", run); err != nil || got.State != "done" {
		t.Fatal(got, err)
	}
}
