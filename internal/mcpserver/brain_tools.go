package mcpserver

import (
	"context"
	"encoding/json"
	"strings"

	"mcpshka/internal/llmgateway"
	"mcpshka/internal/tools/braintools"
)

func registerBrain(r *toolRegistry) {
	llm := func(ctx context.Context, msgs []llmgateway.Message, funcs []llmgateway.Function) (llmgateway.Turn, error) {
		return llmgateway.Shared.Converse(ctx, "brain", msgs, funcs, "")
	}
	call := func(ctx context.Context, name string, args map[string]any) (string, error) {
		res, err := r.invoke(ctx, ToolInvokeInput{Name: name, Arguments: args})
		if err != nil {
			return "", err
		}
		if res.Output != nil {
			raw, _ := json.Marshal(res.Output)
			return string(raw), nil
		}
		return strings.Join(res.Content, "\n"), nil
	}
	braintools.Register(r.install, llm, call)
}
