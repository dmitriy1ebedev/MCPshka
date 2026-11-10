package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestHiddenToolsLeaveListButStayCallable: MCP-163 shortens tools/list, yet a
// hidden tool keeps its handler, is offered by tool_resolve and answers by name.
func TestHiddenToolsLeaveListButStayCallable(t *testing.T) {
	c := catalogClient(t, nil)
	listed := map[string]bool{}
	for _, tool := range catalogTools(t, c) {
		listed[tool.Name] = true
		if hiddenTool(tool.Name) {
			t.Errorf("%s is hidden but still in tools/list", tool.Name)
		}
	}
	if !listed["agent_task"] || !listed["tool_invoke"] || !listed["memory_recall"] {
		t.Fatal("the filter dropped live tools")
	}
	ctx := context.Background()
	res, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "tool_resolve", Arguments: map[string]any{"goal": "codex_capacity_status"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	if !strings.Contains(string(raw), `"name":"codex_capacity_status"`) {
		t.Fatalf("tool_resolve must still offer a hidden tool: %s", raw)
	}
	if _, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "codex_capacity_status", Arguments: map[string]any{}}); err != nil && strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("a hidden tool must answer by name: %v", err)
	}
}
