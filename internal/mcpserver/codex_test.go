package mcpserver

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/idempotency"
	"testing"
)

func TestCodexSubmitRetriesOnlyOnceWithoutRealWorker(t *testing.T) {
	saved := codexRPC
	defer func() { codexRPC = saved }()
	calls := 0
	codexRPC = func(ctx context.Context, op string, input any) (map[string]any, error) {
		if op == "task_submit" {
			calls++
		}
		return map[string]any{"queue_id": "queue_123", "state": "queued"}, nil
	}
	store := idempotency.New(t.TempDir())
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	registry := &toolRegistry{server: server, store: store, readers: map[string]probeHandler{}, tools: map[string]bool{}}
	registerCodexTools(registry, store)
	st, ct := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	args := map[string]any{"session_id": "session_123", "message": "inspect", "idempotency_key": "retry"}
	for range 2 {
		out, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "codex_task_submit", Arguments: args})
		if err != nil || out.IsError {
			t.Fatal("submit failed", err)
		}
	}
	if calls != 1 {
		t.Fatalf("duplicate submission calls=%d", calls)
	}
	args["message"] = "different"
	out, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "codex_task_submit", Arguments: args})
	if err != nil || !out.IsError {
		t.Fatal("retry conflict not rejected", err)
	}
}
