package calllog

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/failure"
)

func TestCallResponseBudget(t *testing.T) {
	payload := strings.Repeat("a", maxResultBytes*3/4)
	structured := map[string]string{"payload": payload}
	duplicate, err := json.Marshal(structured)
	if err != nil {
		t.Fatal(err)
	}
	// Quoting and backslash escaping contribute to the wire limit.
	tooLarge := strings.Repeat("\"", maxResultBytes*3/4)
	for _, tc := range []struct {
		name string
		res  *mcp.CallToolResult
	}{
		{"small", &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}},
		{"duplicate", &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: string(duplicate)}},
			StructuredContent: structured,
		}},
		{"oversize", &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: tooLarge}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			handler := New(dir).Middleware(func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return tc.res, nil
			})
			got, err := handler(context.Background(), "tools/call", &mcp.CallToolRequest{})
			if err != nil {
				t.Fatal(err)
			}
			result := got.(*mcp.CallToolResult)
			wire, err := json.Marshal(result)
			if err != nil || len(wire) > maxResultBytes {
				t.Fatalf("wire bytes=%d, error=%v", len(wire), err)
			}
			journal, err := Read(dir)
			if err != nil || len(journal) != 1 || journal[0].Bytes != len(wire) {
				t.Fatalf("journal=%+v, error=%v", journal, err)
			}
			switch tc.name {
			case "small":
				if result != tc.res {
					t.Fatal("small response changed")
				}
			case "duplicate":
				if result.IsError || result.StructuredContent.(map[string]string)["payload"] != payload {
					t.Fatal("complete structured payload lost")
				}
			case "oversize":
				envelope := result.StructuredContent.(failure.Envelope)
				if !result.IsError || envelope.ErrorCode != "RESPONSE_TOO_LARGE" || envelope.ActualEffect != "unknown" {
					t.Fatalf("oversize response was not fenced: %+v", envelope)
				}
			}
		})
	}
}
