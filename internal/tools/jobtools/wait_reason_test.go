package jobtools

import (
	"strings"
	"testing"

	"mcpshka/internal/heavyqueue"
	"mcpshka/internal/jobs"
)

func TestSkippedTests(t *testing.T) {
	for text, want := range map[string]int{
		"===== 2 passed, 2 skipped in 0.31s =====": 2,
		"Ran 4 tests in 0.01s\n\nOK (skipped=1)":   1,
		"--- SKIP: TestA (0.00s)\n--- SKIP: TestB": 2,
		"ok  	mcpshka/internal/x	0.1s":             0,
	} {
		if got := jobs.SkippedTests(text); got != want {
			t.Errorf("%q: got %d want %d", text, got, want)
		}
	}
}

func TestWaitingReasonNamesQueue(t *testing.T) {
	s := jobs.Snapshot{State: jobs.Running, Queue: &heavyqueue.Status{State: "QUEUED", Position: 2, AheadCount: 1, HeadLabel: "go test ./...", HeadRunningSeconds: 300}}
	if r := waitingReason(s); !strings.Contains(r, "position 2") || !strings.Contains(r, "go test ./...") || !strings.Contains(r, "local=true") {
		t.Fatalf("queue reason: %q", r)
	}
	if r := waitingReason(jobs.Snapshot{State: jobs.Running, QuietSeconds: 400, Process: &jobs.ProcessObservation{LeaderState: "S"}}); !strings.Contains(r, "no output for 400 s") {
		t.Fatalf("quiet reason: %q", r)
	}
	if waitingReason(jobs.Snapshot{State: jobs.Running}) != "" {
		t.Fatal("fresh job needs no reason")
	}
}
