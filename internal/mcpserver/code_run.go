package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/codemode"
	"mcpshka/internal/llmgateway"
	"mcpshka/internal/tools/toolgroup"
)

type CodeRunInput = codemode.Input
type CodeRunResult = codemode.Result

func registerCodeRun(r *toolRegistry) {
	closed := false
	tool := &mcp.Tool{
		Name:        "code_run",
		Description: "Code Mode: run one short JavaScript that chains READ-ONLY MCPshka tools and returns only the final value — many calls, one round trip, intermediate results stay out of the chat. mcp.call(name, args) → output (throws on error); mcp.all([[name, args], …]) — parallel reads; store.set/get/keys — values kept between code_run calls (2 h), so fetch once and filter later; llm.models() starts a model catalog job; llm.ask(question, data, {model, timeout_seconds, budget_seconds}) starts a job returning {text, model, redactions, redaction_types}; llm.compare(question, data, {count:3}) starts a comparison job; a result over 64 KiB is saved as store 'spill:N' with a preview. mcp.mutate(name, args) — one mutating tool with a mutation contract, only with its idempotency_key (else POLICY_DENIED), same Face ID/lease/receipts as a direct call; UNKNOWN → repeat with the same key; up to 10 per run; it returns the tool's own output like mcp.call (no receipt envelope — before/after: mutation_probe {tool, key}). fs_read gives base64 or text by encoding; fs_write takes either name. LLM calls return a background job; use job_wait then job_output for its JSON result. Scripts taking more than 2 s return a job; job_wait then job_output give the result. Limits: timeout_seconds up to 600 s (default 20), 50 calls, no network/fs/shell. Schemas: tool_resolve.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}
	addTool(r, tool, func(ctx context.Context, req *mcp.CallToolRequest, in CodeRunInput) (*mcp.CallToolResult, CodeRunResult, error) {
		out, err := r.codeRun(invocationContext(ctx, req), in)
		return &mcp.CallToolResult{IsError: out.Error != ""}, out, err
	})
}

func (r *toolRegistry) codeRun(ctx context.Context, in CodeRunInput) (CodeRunResult, error) {
	return codemode.RunWithJob(ctx, in, codemode.Host{
		Store:    codemode.Shared,
		LLM:      llmgateway.Shared,
		AsyncLLM: r.receipts.AsyncLLM,
		Allowed: func(name string) bool {
			t := r.lookupTool(name).tool
			return name != "code_run" && name != "tool_invoke" && t != nil && t.Annotations != nil && t.Annotations.ReadOnlyHint
		},
		Operation: func(name string, args map[string]any) (string, map[string]any, error) {
			if err := toolgroup.RetiredError(name); err != nil {
				return "", nil, err
			}
			return toolgroup.Operation(name, args, r.groupActions[name])
		},
		Invoke: func(ctx context.Context, name string, args map[string]any) (any, error) {
			res, err := r.invoke(withRoute(ctx, "code"), ToolInvokeInput{Name: name, Arguments: args})
			if err == nil && res.IsError {
				err = errors.New(strings.Join(res.Content, " "))
			}
			return res.Output, err
		},
	}, r.receipts)
}
