package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRolloutUsageMatchesTaskAndReadsLatestTotal(t *testing.T) {
	sessions := t.TempDir()
	start := time.Date(2026, 11, 30, 23, 59, 59, 0, time.Local)
	task := Task{Agent: Codex, Path: "/root/repos/wt/example", StartedAt: start, FinishedAt: start.Add(time.Minute)}
	const tokenEvent = `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"cached_input_tokens":8,"output_tokens":5,"reasoning_output_tokens":2},"last_token_usage":{"input_tokens":1}}}}`
	write := func(at time.Time, cwd, source, body string) {
		t.Helper()
		dir := filepath.Join(sessions, at.Format("2006/01/02"))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		header := fmt.Sprintf(`{"type":"session_meta","payload":{"timestamp":%q,"cwd":%q,"source":%q}}`, at.UTC().Format(time.RFC3339Nano), cwd, source)
		if err := os.WriteFile(filepath.Join(dir, at.Format("rollout-2006-01-02T15-04-05")+"-session.jsonl"), []byte(header+"\n"+body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(start.Add(-time.Second), task.Path, "exec", fmt.Sprintf(tokenEvent, 99))
	write(start.Add(time.Second), task.Path+"-other", "exec", fmt.Sprintf(tokenEvent, 98))
	write(start.Add(2*time.Second), task.Path, "cli", fmt.Sprintf(tokenEvent, 97))
	write(start.Add(3*time.Second), task.Path, "exec", fmt.Sprintf(tokenEvent, 3)+"\n"+strings.Repeat("x", rolloutTailLimit)+"\n"+
		fmt.Sprintf(tokenEvent, 13)+"\n"+`{"type":"event_msg","payload":{"type":"token_count","info":null}}`+"\n"+`{"type":"event_msg"`)
	write(start.Add(4*time.Second), task.Path, "exec", fmt.Sprintf(tokenEvent, 96))
	want := TokenUsage{Input: 13, Cached: 8, Output: 5, Reasoning: 2}
	if got := rolloutUsage(sessions, task); got == nil || *got != want {
		t.Fatalf("usage = %+v, want %+v", got, want)
	}
	task.FinishedAt = start.Add(2 * time.Second)
	if got := rolloutUsage(sessions, task); got != nil {
		t.Fatalf("unexpected usage: %+v", got)
	}
}
