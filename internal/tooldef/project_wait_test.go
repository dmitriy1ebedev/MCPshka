package tooldef

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/gitops"
	"mcpshka/internal/toolcontract"
)

func TestProjectCommitRetryJoinsPendingDispatch(t *testing.T) {
	var calls atomic.Int32
	unblock := make(chan struct{})
	defer close(unblock)
	started := make(chan struct{})
	run := func(ctx context.Context) (*mcp.CallToolResult, any, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-unblock
		return nil, toolcontract.ProjectCommitResult{}, ctx.Err()
	}
	d := Def{Tool: &mcp.Tool{Name: "project_commit"}, Zero: toolcontract.ProjectCommitResult{}}
	wait := d.projectWaiter(nil, 10*time.Millisecond)
	args := map[string]any{"idempotency_key": "commit", "path": "/project"}
	for attempt := range 2 {
		if attempt == 1 {
			<-started
		}
		_, out, err := wait(context.Background(), args, run)
		if err != nil {
			t.Fatal(err)
		}
		next := out.(toolcontract.ProjectCommitResult).Next
		if next == nil || next.Tool != "project_commit" || next.Arguments["idempotency_key"] != "commit" {
			t.Fatalf("resume: %+v", next)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("dispatch ran %d times", got)
	}
}

func TestCoreInputSuppliesStableKey(t *testing.T) {
	type input struct {
		Path string `json:"path"`
		Key  string `json:"idempotency_key,omitempty"`
	}
	d := New(&mcp.Tool{Name: "fs_write"}, func(context.Context, *mcp.CallToolRequest, input) (*mcp.CallToolResult, gitops.CommitResult, error) {
		return nil, gitops.CommitResult{}, nil
	})
	makeKey := func(path, key string) string {
		t.Helper()
		out, err := d.CoreInput(context.Background(), map[string]any{"path": path, "idempotency_key": key}, input{Path: path, Key: key}, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out.(input).Key
	}
	key := makeKey("/project", "")
	if key == "" || key != makeKey("/project", "") || key == makeKey("/other", "") || makeKey("/project", "given") != "given" {
		t.Fatal("derived key changed on retry or ignored the request")
	}
}
