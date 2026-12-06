package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/jobs"
	"mcpshka/internal/policy"
)

// S5.CM.5: async code_run returns a job at once and the script finishes in it.
func TestCodeRunAsyncReturnsJob(t *testing.T) {
	r := codeRegistry(t)
	p := policy.Default()
	p.AllowedWorkdirs = []string{t.TempDir()}
	manager, err := jobs.New(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	r.receipts = manager
	out, err := r.codeRun(context.Background(), CodeRunInput{Script: "return mcp.call('echo_double', {n: 21}).double", Async: true, TimeoutSeconds: 5})
	if err != nil {
		t.Fatal(err)
	}
	m, _ := out.Result.(map[string]any)
	id, _ := m["job"].(string)
	if id == "" {
		t.Fatalf("no job: %+v", out)
	}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if s, err := manager.Get(id); err == nil && s.State == jobs.Done {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	s, _ := manager.Get(id)
	t.Fatalf("async code_run did not finish: %+v", s)
}

func TestCodeRunHandsOffSameSlowInvocation(t *testing.T) {
	r := codeRegistry(t)
	p := policy.Default()
	p.AllowedWorkdirs = []string{t.TempDir()}
	manager, err := jobs.New(t.TempDir(), p)
	if err != nil {
		t.Fatal(err)
	}
	r.receipts = manager
	var calls atomic.Int32
	resume := make(chan struct{})
	addTool(r, &mcp.Tool{Name: "slow_echo", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in echoIn) (*mcp.CallToolResult, echoOut, error) {
			calls.Add(1)
			select {
			case <-resume:
				return nil, echoOut{Double: in.N * 2}, nil
			case <-ctx.Done():
				return nil, echoOut{}, ctx.Err()
			}
		})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := time.Now()
	out, err := r.codeRun(ctx, CodeRunInput{Script: "return mcp.call('slow_echo', {n: 21}).double"})
	if err != nil || time.Since(started) >= 5*time.Second {
		t.Fatalf("early response took %v: %+v, %v", time.Since(started), out, err)
	}
	receipt, _ := out.Result.(map[string]any)
	id, _ := receipt["job"].(string)
	if id == "" {
		t.Fatalf("missing job receipt: %+v", out)
	}
	finished := manager.Changed(id)
	cancel()
	close(resume)
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("job did not finish after the caller disconnected")
	}
	raw, err := manager.Read(id, "stdout", 0, 4096)
	var result CodeRunResult
	if err != nil || json.Unmarshal([]byte(raw.Text), &result) != nil || result.Result != float64(42) || calls.Load() != 1 {
		t.Fatalf("invocations=%d, output=%+v, err=%v", calls.Load(), raw, err)
	}
	before, err := os.ReadDir(manager.StateDir())
	if err != nil {
		t.Fatal(err)
	}
	fast, err := r.codeRun(context.Background(), CodeRunInput{Script: "return 42"})
	if err != nil || fast.Result != float64(42) {
		t.Fatalf("fast call should stay inline: %+v, %v", fast, err)
	}
	after, err := os.ReadDir(manager.StateDir())
	if err != nil || len(after) != len(before) {
		t.Fatalf("fast call created a job receipt: %v", err)
	}
}
