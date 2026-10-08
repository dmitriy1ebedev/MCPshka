package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/filesystem"
	"mcpshka/internal/jobs"
	"mcpshka/internal/policy"
)

func TestProjectBuildToolStartsAndCompletesBoundedGoBuild(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Makefile"), []byte("build:\n\t@printf ok\n"), 0600); err != nil {
		t.Fatal(err)
	}

	p := &policy.Policy{
		AllowedWorkdirs:       []string{root},
		DeniedCommands:        map[string]struct{}{},
		AllowedCommandClasses: map[policy.CommandClass]bool{policy.ClassReadOnly: true, policy.ClassMutating: true},
	}
	manager, err := jobs.New(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	server := New(manager, filesystem.New(p))
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	serverTransport, clientTransport := mcp.NewInMemoryTransports()

	serverSession, err := server.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	clientSession, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clientSession.Close()

	res, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "project_build",
		Arguments: map[string]any{
			"idempotency_key":    "bounded-build",
			"path":               root,
			"timeout_seconds":    30,
			"output_limit_bytes": 1024 * 1024,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("project_build returned tool error: %+v", res.Content)
	}
	b, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var out ProjectBuildResult
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	if out.Plan.Command != "make" || len(out.Plan.Args) != 1 || out.Plan.Args[0] != "build" {
		t.Fatalf("unexpected build plan: %+v", out.Plan)
	}
	if out.Job.ID == "" {
		t.Fatal("project_build did not return a job id")
	}

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		s, err := manager.Get(out.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		switch s.State {
		case jobs.Done:
			return
		case jobs.Failed, jobs.Cancelled:
			stdout, _ := manager.Read(out.Job.ID, "stdout", 0, 16*1024)
			stderr, _ := manager.Read(out.Job.ID, "stderr", 0, 16*1024)
			t.Fatalf("build ended %s: err=%q stdout=%q stderr=%q", s.State, s.Error, stdout.Text, stderr.Text)
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("project_build job did not finish before test deadline")
}
