package calllog

import (
	"encoding/json"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/failure"
)

const maxResultBytes = 200_000

func boundResult(result *mcp.CallToolResult) (*mcp.CallToolResult, int) {
	raw, err := json.Marshal(result)
	if err == nil && len(raw) <= maxResultBytes {
		return result, len(raw)
	}
	if err == nil && !result.IsError && result.StructuredContent != nil && len(result.Content) == 1 {
		if content, ok := result.Content[0].(*mcp.TextContent); ok && content != nil {
			structured, _ := json.Marshal(result.StructuredContent)
			if content.Text == string(structured) {
				copy := *result
				note := *content
				note.Text = "The complete result is in structuredContent."
				copy.Content = []mcp.Content{&note}
				if compact, err := json.Marshal(&copy); err == nil && len(compact) <= maxResultBytes {
					return &copy, len(compact)
				}
			}
		}
	}
	code, message := "RESPONSE_TOO_LARGE", "MCP response exceeds 200000 bytes. Read the outcome by its original handle or request a smaller page."
	if err != nil {
		code, message = "RESPONSE_ENCODING_FAILED", "MCP response could not be encoded. Read the outcome before repeating a mutation."
	}
	hold := failure.NewHold(failure.FencedUnknown, code, "mcp.response", message, nil)
	bounded := &mcp.CallToolResult{StructuredContent: failure.ToolEnvelope(hold, hold.Error(), false)}
	bounded.SetError(hold)
	raw, _ = json.Marshal(bounded)
	return bounded, len(raw)
}
