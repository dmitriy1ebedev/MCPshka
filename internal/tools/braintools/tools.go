// Package braintools exposes the LLM brain (internal/brain) as brain_ask.
package braintools

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/brain"
	"mcpshka/internal/tooldef"
)

// AskInput is one task for the brain.
type AskInput struct {
	Task           string `json:"task" jsonschema:"Задача своими словами, как владелец сказал бы её в чате."`
	MaxSteps       int    `json:"max_steps,omitempty" jsonschema:"Сколько вызовов инструментов можно сделать (1..30, по умолчанию 12)."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Ключ повтора: тот же ключ не запускает задачу дважды."`
}

// Register adds brain_ask. llm and call come from the server: call is the
// same path as tool_invoke, so policy and approvals apply unchanged.
func Register(add func(tooldef.Def), llm brain.LLM, call brain.Call) {
	add(tooldef.New(&mcp.Tool{Name: "brain_ask", Description: "Отдать задачу «мозгу» MCPshka — модели с вызовом функций из llm.json (brain_model, напр. GigaChat-2-Max): она сама находит инструменты (tool_resolve), вызывает их тем же путём, что tool_invoke, и отвечает текстом с трассой шагов. Одобрения, Face ID и агенты — только владелец.", Annotations: &mcp.ToolAnnotations{}}, func(ctx context.Context, _ *mcp.CallToolRequest, in AskInput) (*mcp.CallToolResult, brain.Result, error) {
		out, err := brain.Run(ctx, llm, call, in.Task, in.MaxSteps)
		return nil, out, err
	}))
}
