package agents

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"mcpshka/internal/heavyqueue"
)

func TestAgentOutputBoundedWithoutBreakingChildOrLosingOutcome(t *testing.T) {
	report := filepath.Join(t.TempDir(), "report.md")
	cmd := exec.Command("/bin/sh", "-c", "printf 'FIRST\\n'; i=0; while [ $i -lt 8000 ]; do printf 'long process output line %s\\n' $i; i=$((i+1)); done; printf 'LAST ✅\\n'; exit 3")
	tail, err := runCommand(context.Background(), cmd, Claude, report)
	if cmd.ProcessState.ExitCode() != 3 || err == nil {
		t.Fatal("child exit changed", cmd.ProcessState, err)
	}
	if len(tail) > 64<<10 || !strings.HasPrefix(tail, "FIRST\n") || !strings.Contains(tail, "LAST ✅") || !strings.Contains(tail, "bytes omitted") {
		t.Fatal("bounded head/tail or truncation proof lost", len(tail))
	}
	data, readErr := os.ReadFile(report)
	if readErr != nil || len(data) > 64<<10 || !utf8.Valid(data) {
		t.Fatal("unbounded or invalid report", len(data), readErr)
	}
}

func TestCodexReportCannotFollowSymlink(t *testing.T) {
	dir := t.TempDir()
	secret, report := filepath.Join(dir, "secret"), filepath.Join(dir, "report")
	if err := os.WriteFile(secret, []byte("private-target-never-read"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, report); err != nil {
		t.Fatal(err)
	}
	tail, err := runCommand(context.Background(), exec.Command("/bin/sh", "-c", "printf stdout-only"), Codex, report)
	if err != nil || strings.Contains(tail, "private-target") || !strings.Contains(tail, "stdout-only") {
		t.Fatal("followed report symlink", err)
	}
}

func TestAgentTaskTailAlwaysValidUTF8(t *testing.T) {
	priorQueue, priorDir := taskHeavyQueue, taskDir
	t.Cleanup(func() { taskHeavyQueue, taskDir = priorQueue, priorDir })
	taskDir = t.TempDir()
	taskHeavyQueue = heavyqueue.Queue{Dir: t.TempDir(), Ready: func() (bool, string) { return true, "" }}
	const id = "1234567890abcdef"
	if err := os.WriteFile(filepath.Join(taskDir, id+".prompt"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	task, err := RunTask(context.Background(), id, Codex, t.TempDir(), func(context.Context, string, string, string, string) (string, error) {
		return strings.Repeat("✅", 4000) + "END", nil
	})
	if err != nil || len(task.Tail) > 8<<10 || !utf8.ValidString(task.Tail) || !strings.HasSuffix(task.Tail, "END") {
		t.Fatal("invalid task tail", len(task.Tail), err)
	}
}

func TestCapacityErrorDoesNotClaimNoPriorEffect(t *testing.T) {
	text := (&CapacityError{Agent: Codex}).Error()
	if strings.Contains(text, "no work") || !strings.Contains(text, "reconcile") {
		t.Fatal("provider text fabricated no-effect proof", text)
	}
}

func TestAgentReportReadIsBoundedAndWritesRejectLinks(t *testing.T) {
	dir := t.TempDir()
	report := filepath.Join(dir, "large")
	data := strings.Repeat("x", 2<<20) + "FINAL✅"
	if err := os.WriteFile(report, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := readReportTail(report)
	if err != nil || len(got) > 64<<10 || !strings.HasSuffix(string(got), "FINAL✅") {
		t.Fatal("unbounded final report", len(got), err)
	}
	target := filepath.Join(dir, "target")
	original := []byte("preserved user data")
	if err := os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	for _, hard := range []bool{false, true} {
		link := filepath.Join(dir, map[bool]string{false: "symlink", true: "hardlink"}[hard])
		var err error
		if hard {
			err = os.Link(target, link)
		} else {
			err = os.Symlink(target, link)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := writeReport(link, []byte("overwrite")); err == nil {
			t.Fatal("report link accepted", hard)
		}
		got, err := os.ReadFile(target)
		if err != nil || string(got) != string(original) {
			t.Fatal("report write clobbered linked file", err)
		}
	}
}
