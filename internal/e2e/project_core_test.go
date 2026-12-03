package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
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
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "tool_invoke", Arguments: map[string]any{"name": name, "arguments": args}})
		if err != nil || res.IsError {
			t.Fatalf("%s: %v %v", name, res, err)
		}
		data, err := json.Marshal(res.StructuredContent.(map[string]any)["output"])
		if err != nil {
			t.Fatal(err)
		}
		if out != nil {
			if err := json.Unmarshal(data, out); err != nil {
				t.Fatal(err)
			}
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
		"lease_token": lease.Token,
	}, nil)
	var tested struct {
		Job jobs.Snapshot `json:"job"`
	}
	invoke("project_test", map[string]any{
		"path": s.work, "lease_token": lease.Token,
	}, &tested)
	if tested.Job.ExitCode == nil || *tested.Job.ExitCode != 0 {
		t.Fatalf("test did not pass within one call: %+v", tested.Job)
	}
	invoke("project_commit", map[string]any{
		"path": s.work, "files": []string{"payload.txt"}, "message": "update payload", "lease_token": lease.Token,
	}, nil)
	if got := git("show", "HEAD:payload.txt"); got != "after\n" {
		t.Fatalf("committed payload = %q", got)
	}
	if got := git("status", "--porcelain"); got != "" {
		t.Fatalf("worktree still dirty: %s", got)
	}
}
