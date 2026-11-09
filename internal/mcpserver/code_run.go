package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/codemode"
)

// code_run (internal/codemode): stage 1 is read-only — mcp.call reaches only
// tools annotated ReadOnlyHint, through r.invoke, the same wrapper as
// tool_invoke (scope, audit, receipts, tool_usage spans with route=code).

type CodeRunInput = codemode.Input
type CodeRunResult = codemode.Result

func registerCodeRun(r *toolRegistry) {
	closed := false
	tool := &mcp.Tool{
		Name:        "code_run",
		Description: "Code Mode: run one short JavaScript that chains READ-ONLY MCPshka tools (mcp.call(name, args) → output object; throws on error) and returns only the final value — many calls, one round trip, intermediate results stay out of the chat. Mutating tools are refused (POLICY_DENIED): call those directly. Limits: 60 s, 50 calls, 64 KiB result, no network/fs/shell. Schemas: tool_resolve.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}
	captureCapability[CodeRunInput, CodeRunResult](r, tool)
	mcp.AddTool(r.server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in CodeRunInput) (*mcp.CallToolResult, CodeRunResult, error) {
		out, err := r.codeRun(invocationContext(ctx, req), in)
		return &mcp.CallToolResult{IsError: out.Error != ""}, out, err
	})
}

func (r *toolRegistry) codeRun(ctx context.Context, in CodeRunInput) (CodeRunResult, error) {
	return codemode.Run(ctx, in, codemode.Host{
		Allowed: func(name string) bool {
			if name == "code_run" || name == "tool_invoke" {
				return false
			}
			r.catalogMu.RLock()
			defer r.catalogMu.RUnlock()
			t := r.catalog[name]
			return t != nil && t.Annotations != nil && t.Annotations.ReadOnlyHint
		},
		Invoke: func(ctx context.Context, name string, args map[string]any) (any, error) {
			res, err := r.invoke(withRoute(ctx, "code"), ToolInvokeInput{Name: name, Arguments: args})
			if err == nil && res.IsError {
				err = errors.New(strings.Join(res.Content, " "))
			}
			return res.Output, err
		},
	})
}
