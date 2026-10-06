package jobs

import (
	"os/exec"
	"testing"
	"time"

	"remoutka/internal/policy"
)

func testManager(t *testing.T) (*Manager, string) {
	t.Helper()
	work := t.TempDir()
	state := t.TempDir()
	p := &policy.Policy{
		AllowedWorkdirs: []string{work},
		DeniedCommands:  map[string]struct{}{},
	}
	m, err := New(state, p)
	if err != nil {
		t.Fatal(err)
	}
	return m, work
}

func waitForTerminal(t *testing.T, m *Manager, id string) Snapshot {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		s, err := m.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if s.State != Running && s.State != Cancelling {
			return s
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not reach terminal state")
	return Snapshot{}
}

func TestJobOutputCursor(t *testing.T) {
	m, work := testManager(t)
	printf, err := exec.LookPath("printf")
	if err != nil {
		t.Skip("printf not found")
	}
	j, err := m.Start(printf, []string{"hello"}, work)
	if err != nil {
		t.Fatal(err)
	}
	s := waitForTerminal(t, m, j.ID)
	if s.State != Done || s.ExitCode == nil || *s.ExitCode != 0 {
		t.Fatalf("unexpected final state: %+v", s)
	}

	first, err := m.Read(j.ID, "stdout", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if first.Text != "he" || first.NextCursor != 2 || !first.Truncated {
		t.Fatalf("unexpected first read: %+v", first)
	}

	second, err := m.Read(j.ID, "stdout", first.NextCursor, 16)
	if err != nil {
		t.Fatal(err)
	}
	if second.Text != "llo" || second.NextCursor != 5 || second.Truncated {
		t.Fatalf("unexpected second read: %+v", second)
	}
}

func TestOutputHardCap(t *testing.T) {
	m, work := testManager(t)
	seq, err := exec.LookPath("seq")
	if err != nil {
		t.Skip("seq not found")
	}
	j, err := m.Start(seq, []string{"1", "30000"}, work)
	if err != nil {
		t.Fatal(err)
	}
	waitForTerminal(t, m, j.ID)

	out, err := m.Read(j.ID, "stdout", 0, MaxReadLimit*4)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Text) > MaxReadLimit {
		t.Fatalf("read exceeded hard cap: %d", len(out.Text))
	}
	if !out.Truncated {
		t.Fatalf("expected large output to be truncated: total=%d", out.TotalBytes)
	}
}

func TestCancelKillsJob(t *testing.T) {
	m, work := testManager(t)
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep not found")
	}
	j, err := m.Start(sleep, []string{"10"}, work)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Cancel(j.ID); err != nil {
		t.Fatal(err)
	}
	s := waitForTerminal(t, m, j.ID)
	if s.State != Cancelled {
		t.Fatalf("want cancelled, got %+v", s)
	}
}

func TestDeniedCommand(t *testing.T) {
	work := t.TempDir()
	p := &policy.Policy{
		AllowedWorkdirs: []string{work},
		DeniedCommands:  map[string]struct{}{"sleep": {}},
	}
	m, err := New(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep not found")
	}
	if _, err := m.Start(sleep, []string{"1"}, work); err == nil {
		t.Fatal("expected denied command error")
	}
}
