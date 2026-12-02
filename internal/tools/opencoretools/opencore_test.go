package opencoretools

import (
	"context"
	"errors"
	"os/exec"
	"testing"

	"mcpshka/internal/idempotency"
	"mcpshka/internal/jobs"
	"mcpshka/internal/tooldef"
)

func TestPublishQueuesPinnedJobAndRecoversLostAdmission(t *testing.T) {
	root := t.TempDir()
	pinned := Root
	Root = root
	t.Cleanup(func() { Root = pinned })
	for _, args := range [][]string{
		{"init", "-qb", "main"},
		{"-c", "user.name=test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-qm", "fixture"},
	} {
		if raw, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("Git fixture: %s %v", raw, err)
		}
	}
	store := idempotency.New(t.TempDir())
	var def tooldef.Def
	calls := 0
	var admitted jobs.Snapshot
	Register(func(d tooldef.Def) {
		if d.Tool.Name == "opencore_publish" {
			def = d
		}
	}, store, func(context.Context, string) error { return nil }, func(context.Context) string { return "owner" },
		func(cmd string, args []string, cwd string, opts jobs.StartOptions) (jobs.Snapshot, error) {
			calls++
			if cwd != root || cmd != command || len(args) != 3 || args[0] != Worker || !shaRE.MatchString(args[1]) || !opts.LowPriority || opts.ReservedID == "" {
				t.Fatalf("unbounded or unpinned publication: %s %v %s %+v", cmd, args, cwd, opts)
			}
			admitted = jobs.Snapshot{ID: opts.ReservedID, Command: cmd, Args: args, State: jobs.Queued}
			return jobs.Snapshot{}, errors.New("lost admission reply")
		}, func(id string) (jobs.Snapshot, error) {
			if id != admitted.ID {
				return jobs.Snapshot{}, errors.New("no job")
			}
			return admitted, nil
		})
	in := PublishInput{Version: "0.19.5", AdminSessionID: "fixture", IdempotencyKey: "retry"}
	if _, _, err := def.Handler(t.Context(), nil, in); err == nil {
		t.Fatal("lost response must enter reconciliation")
	}
	if _, out, err := def.Handler(t.Context(), nil, in); err != nil || out.(jobs.Snapshot).ID != admitted.ID || calls != 1 {
		t.Fatalf("lost admission replayed or held: %+v calls=%d err=%v", out, calls, err)
	}
}
