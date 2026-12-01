package mcpserver

import (
	"context"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/authn"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/releasequeue"
)

func TestModuleShipReplaysCurrentReleaseStatus(t *testing.T) {
	r := &toolRegistry{
		server: mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil),
		store:  idempotency.New(t.TempDir()), tools: map[string]bool{},
		readers: map[string]probeHandler{},
	}
	r.readers["issue_get"] = func(_ context.Context, args map[string]any) (any, error) {
		if args["id"] != "MCP-234" {
			return nil, fmt.Errorf("wrong card in probe: %v", args)
		}
		return args, nil
	}
	stage, calls := "CARD_TEST", 0
	addTool(r, &mcp.Tool{Name: "module_ship"}, func(context.Context, *mcp.CallToolRequest, releasequeue.CardInput) (*mcp.CallToolResult, map[string]string, error) {
		calls++
		return nil, map[string]string{"stage": stage}, nil
	})
	ctx := authn.WithIdentity(context.Background(), authn.Identity{ID: "test-owner", Role: "operator", Scopes: []string{"*"}})
	input := map[string]any{"card": "MCP-234", "branch": "feat/card", "commit": "0123456789012345678901234567890123456789", "admin_session_id": "session", "idempotency_key": "card-replay"}
	for _, want := range []string{"CARD_TEST", "DONE"} {
		stage = want
		result, out, err := r.lookupTool("module_ship").invoke(ctx, input)
		if current, ok := out.(map[string]string); err != nil || result != nil && result.IsError || !ok || current["stage"] != want {
			t.Fatalf("want %s, got %+v, %v, %v", want, result, out, err)
		}
	}
	input["card"] = "MCP-235"
	result, _, err := r.lookupTool("module_ship").invoke(ctx, input)
	if calls != 2 || err == nil && (result == nil || !result.IsError) {
		t.Fatalf("changed request reached handler: calls=%d, result=%+v, err=%v", calls, result, err)
	}
}
