package mcpserver

import (
	"context"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/authn"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/tools/releaseops"
)

func TestReleaseBuildPrepareReplaysCurrentState(t *testing.T) {
	r := &toolRegistry{
		server: mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil),
		store:  idempotency.New(t.TempDir()), tools: map[string]bool{},
		readers: map[string]probeHandler{
			"state_status": func(context.Context, map[string]any) (any, error) { return "ready", nil },
		},
	}
	state, calls := "PREPARING", 0
	addTool(r, &mcp.Tool{Name: "release_build_prepare"}, func(context.Context, *mcp.CallToolRequest, releaseops.ReleaseBuildPrepareInput) (*mcp.CallToolResult, map[string]string, error) {
		calls++
		return nil, map[string]string{"state": state}, nil
	})
	ctx := authn.WithIdentity(context.Background(), authn.Identity{ID: "test-owner", Role: "operator", Scopes: []string{"*"}})
	input := map[string]any{"path": "/repo", "commit": "0123456789012345678901234567890123456789", "admin_session_id": "session", "idempotency_key": "build"}
	for _, want := range []string{"PREPARING", "SEALED"} {
		state = want
		result, out, err := r.lookupTool("release_build_prepare").invoke(ctx, input)
		if current, ok := out.(map[string]string); err != nil || result != nil && result.IsError || !ok || current["state"] != want {
			t.Fatalf("want %s, got %+v, %v, %v", want, result, out, err)
		}
	}
	input["attempt"] = 2
	result, _, err := r.lookupTool("release_build_prepare").invoke(ctx, input)
	if calls != 2 || err == nil && (result == nil || !result.IsError) {
		t.Fatalf("changed request reached handler: calls=%d, result=%+v, err=%v", calls, result, err)
	}
}
