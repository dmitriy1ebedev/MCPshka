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
	"mcpshka/internal/projectprofile"
)

func TestProjectProfileAndRunTools(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/profiled\n\ngo 1.26\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, ".mcpshka")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	profile := projectprofile.Profile{
		Schema: projectprofile.SchemaV1,
		Name:   "test-profile",
		Match:  projectprofile.Match{Module: "example.test/profiled", Markers: []string{"go.mod"}},
		Workflows: map[string]projectprofile.Workflow{
			"check": {
				Command: "printf", Args: []string{"profile-ok"},
				TimeoutSeconds: 20, OutputLimitBytes: 4096,
			},
		},
	}
	data, err := json.Marshal(profile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "profile.json"), data, 0600); err != nil {
		t.Fatal(err)
	}

	p := &policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}}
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

	profileRes, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name:      "project_profile",
		Arguments: map[string]any{"path": root},
	})
	if err != nil {
		t.Fatal(err)
	}
	if profileRes.IsError {
		t.Fatalf("project_profile returned error: %+v", profileRes.Content)
	}
	profileJSON, err := json.Marshal(profileRes.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var resolved projectprofile.Resolution
	if err := json.Unmarshal(profileJSON, &resolved); err != nil {
		t.Fatal(err)
	}
	if resolved.Profile.Name != "test-profile" || resolved.Source != "repository" {
		t.Fatalf("unexpected profile: %+v", resolved)
	}

	runRes, err := clientSession.CallTool(ctx, &mcp.CallToolParams{
		Name: "project_run",
		Arguments: map[string]any{
			"path":               root,
			"workflow":           "check",
			"timeout_seconds":    10,
			"output_limit_bytes": 2048,
			"idempotency_key":    "profile-run-test",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if runRes.IsError {
		t.Fatalf("project_run returned error: %+v", runRes.Content)
	}
	runJSON, err := json.Marshal(runRes.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	var run ProjectRunResult
	if err := json.Unmarshal(runJSON, &run); err != nil {
		t.Fatal(err)
	}
	if run.Plan.Profile != "test-profile" || run.Plan.Workflow != "check" || run.Job.ID == "" {
		t.Fatalf("unexpected run result: %+v", run)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		snap, err := manager.Get(run.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if snap.State == jobs.Done {
			out, err := manager.Read(run.Job.ID, "stdout", 0, 4096)
			if err != nil {
				t.Fatal(err)
			}
			if out.Text != "profile-ok" {
				t.Fatalf("unexpected output %q", out.Text)
			}
			if snap.OutputLimitBytes != 2048 {
				t.Fatalf("request did not tighten profile output cap: %+v", snap)
			}
			return
		}
		if snap.State == jobs.Failed || snap.State == jobs.Cancelled {
			t.Fatalf("profile job ended %s: %+v", snap.State, snap)
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("profile workflow did not finish")
}

func TestProfileJobOptionsCannotRaiseLimits(t *testing.T) {
	plan := projectprofile.Plan{TimeoutSeconds: 30, OutputLimitBytes: 4096}
	opts := profileJobOptions(plan, 300, 65536)
	if got := int64(opts.Timeout / time.Second); got != 30 {
		t.Fatalf("timeout=%d want=30", got)
	}
	if opts.OutputLimitBytes != 4096 {
		t.Fatalf("output_limit=%d want=4096", opts.OutputLimitBytes)
	}

	opts = profileJobOptions(plan, 5, 1024)
	if got := int64(opts.Timeout / time.Second); got != 5 {
		t.Fatalf("tightened timeout=%d want=5", got)
	}
	if opts.OutputLimitBytes != 1024 {
		t.Fatalf("tightened output_limit=%d want=1024", opts.OutputLimitBytes)
	}
}
