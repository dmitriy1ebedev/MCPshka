package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/jobs"
)

func TestProjectCoreWithoutOptionalServices(t *testing.T) {
	t.Setenv("MCPSHKA_DISABLE_OPTIONAL_SERVICES", "1")
	s := newStand(t)
	cs := s.connect()
	defer cs.Close()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = s.work
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	for name, content := range map[string]string{
		"payload.txt": "before\n",
		"Makefile":    "test:\n\tgrep -qx after payload.txt\n",
	} {
		if err := os.WriteFile(filepath.Join(s.work, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q", "-b", "main")
	git("add", "Makefile", "payload.txt")
	git("-c", "user.name=E2E", "-c", "user.email=e2e@example.test", "commit", "-qm", "seed")

	for _, name := range []string{"memory_recall", "forge_ci", "mission_status"} {
		if _, e := call(t, cs, "tool_invoke", map[string]any{"name": name, "arguments": map[string]any{}}, nil); !strings.Contains(e, "unknown tool") {
			t.Fatalf("%s should be disabled: %s", name, e)
		}
	}
	invoke := func(name string, args map[string]any, out any) {
		t.Helper()
		if _, e := call(t, cs, name, args, out); e != "" {
			t.Fatalf("%s: %s", name, e)
		}
	}
	var lease struct {
		Token string `json:"token"`
	}
	invoke("project_lease_acquire", map[string]any{"path": s.work, "owner": "core-e2e", "idempotency_key": "acquire"}, &lease)
	file := filepath.Join(s.work, "payload.txt")
	var read struct {
		SHA256 string `json:"sha256"`
	}
	invoke("fs_read", map[string]any{"path": file}, &read)
	invoke("fs_patch", map[string]any{
		"path": file, "expected_sha256": read.SHA256, "old_text": "before", "new_text": "after",
		"idempotency_key": "patch", "lease_token": lease.Token,
	}, nil)
	var tested struct {
		Job jobs.Snapshot `json:"job"`
	}
	invoke("project_test", map[string]any{
		"path": s.work, "idempotency_key": "test", "lease_token": lease.Token,
	}, &tested)
	deadline := time.Now().Add(20 * time.Second)
	for {
		var result struct {
			Status jobs.Snapshot `json:"status"`
		}
		invoke("job_wait", map[string]any{"job_id": tested.Job.ID, "timeout_seconds": 2}, &result)
		if result.Status.ExitCode != nil && *result.Status.ExitCode == 0 {
			break
		}
		if result.Status.State != jobs.Queued && result.Status.State != jobs.Running || time.Now().After(deadline) {
			t.Fatalf("test did not pass: %+v", result.Status)
		}
	}
	invoke("project_commit", map[string]any{
		"path": s.work, "files": []string{"payload.txt"}, "message": "update payload", "idempotency_key": "commit", "lease_token": lease.Token,
	}, nil)
	if got := git("show", "HEAD:payload.txt"); got != "after\n" {
		t.Fatalf("committed payload = %q", got)
	}
	if got := git("status", "--porcelain"); got != "" {
		t.Fatalf("worktree still dirty: %s", got)
	}
}
