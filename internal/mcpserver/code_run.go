package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/codemode"
	"mcpshka/internal/llmgateway"
)

// llm is the outside cheap model for llm.ask (FreeLLMAPI, /etc/mcpshka/llm.json);
// without that file every ask is LLM_UNAVAILABLE and nothing is sent.
var llm = &llmgateway.Gateway{JournalPath: filepath.Join(stateDirOr("/var/lib/mcpshka/state"), "llm", "sends.jsonl")}

const llmSystem = "Ты помощник, который сжимает данные инструментов для другого ИИ. Отвечай коротко, по-русски, только фактами из данных; чего нет в данных — пиши «нет данных»."

func stateDirOr(def string) string {
	if d := os.Getenv("MCPSHKA_STATE_DIR"); d != "" {
		return d
	}
	return def
}

// code_run (internal/codemode): stage 1 is read-only — mcp.call reaches only
// tools annotated ReadOnlyHint, through r.invoke, the same wrapper as
// tool_invoke (scope, audit, receipts, tool_usage spans with route=code).

type CodeRunInput = codemode.Input
type CodeRunResult = codemode.Result

func registerCodeRun(r *toolRegistry) {
	closed := false
	tool := &mcp.Tool{
		Name:        "code_run",
		Description: "Code Mode: run one short JavaScript that chains READ-ONLY MCPshka tools and returns only the final value — many calls, one round trip, intermediate results stay out of the chat. mcp.call(name, args) → output (throws on error); mcp.all([[name, args], …]) — parallel reads; store.set/get/keys — values kept between code_run calls (2 h), so fetch once and filter later; llm.ask(question, data, {model}) — cheap outside model (FreeLLMAPI) behind a secret filter, for digesting big data; ask 2–3 models (e.g. via mcp-free models list) and compare for a quorum; a result over 64 KiB is saved as store 'spill:N' with a preview. Mutating tools are refused (POLICY_DENIED): call those directly. Limits: 60 s, 50 calls, no network/fs/shell. Schemas: tool_resolve.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}
	addTool(r, tool, func(ctx context.Context, req *mcp.CallToolRequest, in CodeRunInput) (*mcp.CallToolResult, CodeRunResult, error) {
		out, err := r.codeRun(invocationContext(ctx, req), in)
		return &mcp.CallToolResult{IsError: out.Error != ""}, out, err
	})
}

func (r *toolRegistry) codeRun(ctx context.Context, in CodeRunInput) (CodeRunResult, error) {
	return codemode.Run(ctx, in, codemode.Host{
		Store: codemode.Shared,
		Ask: func(ctx context.Context, question, data, model string) (string, error) {
			return llm.Ask(ctx, "code_run", llmSystem, question+"\n\nДанные:\n"+data, model)
		},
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
