package memory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSyncSessionsIncremental(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	dir := t.TempDir()
	cc := filepath.Join(dir, "-root", "a.jsonl")
	if err := os.MkdirAll(filepath.Dir(cc), 0o700); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"type":"user","timestamp":"2026-11-23T10:00:00Z","message":{"role":"user","content":"собери релиз, токен ` + fakeGitHubToken + `"}}`,
		`{"type":"assistant","timestamp":"2026-11-23T10:00:05Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"x"}]}}`,
		`{"type":"user","timestamp":"2026-11-23T10:00:06Z","message":{"role":"user","content":[{"type":"tool_result","content":"secret output"}]}}`,
		`{"type":"assistant","timestamp":"2026-11-23T10:00:07Z","message":{"role":"assistant","content":[{"type":"text","text":"промежуточно"}]}}`,
		`{"type":"assistant","timestamp":"2026-11-23T10:00:09Z","message":{"role":"assistant","content":[{"type":"text","text":"Выпуск 0.17.5 установлен"}]}}`,
	}
	if err := os.WriteFile(cc, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(dir, "2026", "b.jsonl")
	_ = os.MkdirAll(filepath.Dir(codex), 0o700)
	_ = os.WriteFile(codex, []byte(`{"timestamp":"2026-11-23T11:00:00Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>cwd</environment_context>"}]}}
{"timestamp":"2026-11-23T11:00:01Z","type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<config>почини lane</config>"}]}}
{"timestamp":"2026-11-23T11:00:02Z","type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"lane починен"}]}}
`), 0o600)
	rep, err := s.SyncSessions(ctx, []string{dir})
	if err != nil || rep.Files != 2 || rep.Chunks != 2 || rep.State != "completed" || rep.Processed != 2 {
		t.Fatalf("first sync %+v %v", rep, err)
	}
	hits, _ := s.InboxNext(ctx, 5)
	all := ""
	for _, h := range hits {
		all += h.Body
	}
	for _, want := range []string{"owner: собери релиз", "assistant: Выпуск 0.17.5 установлен", "owner: <config>почини lane</config>", "assistant: lane починен"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in %q", want, all)
		}
	}
	for _, bad := range []string{fakeGitHubToken, "secret output", "промежуточно", "environment_context"} {
		if strings.Contains(all, bad) {
			t.Fatalf("leaked %q", bad)
		}
	}
	if again, _ := s.SyncSessions(ctx, []string{dir}); again.Files != 0 || again.Chunks != 0 || again.State != "idle" {
		t.Fatalf("rerun not idempotent: %+v", again)
	}
	f, _ := os.OpenFile(cc, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString(`{"type":"user","timestamp":"2026-11-23T12:00:00Z","message":{"role":"user","content":"теперь память"}}` + "\n" + `{"type":"user","timestamp":"2026-11-23T12:00:0`)
	f.Close()
	next, err := s.SyncSessions(ctx, []string{dir})
	if err != nil || next.Files != 1 || next.Chunks != 1 || next.Inbox.Pending != 3 {
		t.Fatalf("append sync %+v %v", next, err)
	}
}

func TestSyncSessionsPartialLineHasNoEffect(t *testing.T) {
	s := store(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pending.jsonl"), []byte("{\"type\":\"user\""), 0600); err != nil {
		t.Fatal(err)
	}
	report, err := s.SyncSessions(context.Background(), []string{dir})
	if err != nil || report.State != "no_effect" || report.Effect || report.NextSafeAction == "" {
		t.Fatal(report, err)
	}
}

func TestSyncSessionsFinalAndArchivedRollout(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	dir := t.TempDir()
	active, archive := filepath.Join(dir, "sessions"), filepath.Join(dir, "archived_sessions")
	for _, root := range []string{active, archive} {
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(active, "rollout-fixture.jsonl")
	first := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"real prompt"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","phase":"commentary","content":[{"type":"output_text","text":"discard commentary"}]}}
{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"discard tool preface"}]}}
{"type":"response_item","payload":{"type":"custom_tool_call","input":"discard tool input"}}
`
	if err := os.WriteFile(file, []byte(first), 0600); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) {
		t.Helper()
		f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.WriteString(text)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	roots := []string{active, archive}
	if rep, err := s.SyncSessions(ctx, roots); err != nil || rep.Chunks != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	moved := filepath.Join(archive, filepath.Base(file))
	if err := os.Rename(file, moved); err != nil {
		t.Fatal(err)
	}
	write(moved, `{"type":"response_item","payload":{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"Codex final"}]}}
{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"Codex final"}}
`)
	claude := filepath.Join(active, "claude.jsonl")
	if err := os.WriteFile(claude, []byte(`{"type":"user","message":{"role":"user","content":"Claude prompt"}}
{"type":"user","isMeta":true,"message":{"role":"user","content":"discard injected"}}
{"type":"assistant","message":{"role":"assistant","stop_reason":"tool_use","content":[{"type":"text","text":"discard Claude preface"}]}}
{"type":"assistant","message":{"role":"assistant","stop_reason":"end_turn","content":[{"type":"text","text":"Claude final"}]}}
`), 0600); err != nil {
		t.Fatal(err)
	}
	if rep, err := s.SyncSessions(ctx, roots); err != nil || rep.Chunks != 2 || rep.Inbox.Pending != 3 {
		t.Fatalf("%+v %v", rep, err)
	}
	hits, err := s.InboxNext(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	for _, h := range hits {
		body.WriteString(h.Body)
	}
	for _, want := range []string{"real prompt", "Claude prompt", "Codex final", "Claude final"} {
		if strings.Count(body.String(), want) != 1 {
			t.Fatalf("want one %q in %q", want, body.String())
		}
	}
	if strings.Contains(body.String(), "discard") {
		t.Fatalf("unexpected input in %q", body.String())
	}
}

func TestSyncSessionsPrunesOnlyOldFullySynced(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	dir := t.TempDir()
	line := `{"type":"user","timestamp":"2026-11-23T10:00:00Z","message":{"role":"user","content":"старый разговор"}}` + "\n"
	old, fresh := filepath.Join(dir, "old.jsonl"), filepath.Join(dir, "fresh.jsonl")
	for _, f := range []string{old, fresh} {
		if err := os.WriteFile(f, []byte(line), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	long := time.Now().Add(-SessionKeep - time.Hour)
	if err := os.Chtimes(old, long, long); err != nil {
		t.Fatal(err)
	}
	// Never synced: an old file is kept until its text is in the inbox.
	if rep, err := s.SyncSessions(ctx, []string{dir}); err != nil || rep.Pruned != 0 {
		t.Fatalf("first sync %+v %v", rep, err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("unsynced transcript removed")
	}
	rep, err := s.SyncSessions(ctx, []string{dir})
	if err != nil || rep.Pruned != 1 {
		t.Fatalf("second sync %+v %v", rep, err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old synced transcript kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatal("recent transcript removed")
	}
}
