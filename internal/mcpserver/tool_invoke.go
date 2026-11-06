package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// toolInvoker runs one registered tool through its complete wrapper:
// scope check, admission gate, retry key, receipts and probes. tool_invoke
// adds nothing and skips nothing, so it never widens what a caller may do.
type toolInvoker func(ctx context.Context, args map[string]any) (*mcp.CallToolResult, any, error)

type invocationRequestKey struct{}

func invocationContext(ctx context.Context, req *mcp.CallToolRequest) context.Context {
	if req == nil {
		return ctx
	}
	return context.WithValue(ctx, invocationRequestKey{}, req)
}

func invokerFor[In, Out any](wrapped func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error), tool *mcp.Tool) toolInvoker {
	name := tool.Name
	rawSchema, err := json.Marshal(capabilitySchema[In](tool.InputSchema, true))
	if err != nil {
		panic(fmt.Errorf("tool %s input schema: %w", name, err))
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(rawSchema, &schema); err != nil {
		panic(fmt.Errorf("tool %s input schema: %w", name, err))
	}
	resolved, err := schema.Resolve(&jsonschema.ResolveOptions{ValidateDefaults: true})
	if err != nil {
		panic(fmt.Errorf("tool %s input schema: %w", name, err))
	}
	return func(ctx context.Context, args map[string]any) (*mcp.CallToolResult, any, error) {
		if args == nil {
			args = map[string]any{}
		}
		// Match SDK defaults and validation on a private JSON value.
		raw, err := json.Marshal(args)
		if err != nil {
			return nil, nil, err
		}
		var normalized any
		if err := json.Unmarshal(raw, &normalized); err != nil {
			return nil, nil, err
		}
		if err := resolved.ApplyDefaults(&normalized); err != nil {
			return nil, nil, fmt.Errorf("applying tool schema defaults: %w", err)
		}
		if err := resolved.Validate(&normalized); err != nil {
			return nil, nil, fmt.Errorf("arguments do not match the tool schema: %w", err)
		}
		raw, err = json.Marshal(normalized)
		if err != nil {
			return nil, nil, err
		}
		var in In
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			return nil, nil, fmt.Errorf("arguments do not match the tool schema: %w", err)
		}
		request := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: name, Arguments: raw}}
		if original, ok := ctx.Value(invocationRequestKey{}).(*mcp.CallToolRequest); ok && original != nil {
			params := request.Params
			*request = *original
			request.Params = params
			if original.Params != nil {
				params := *original.Params
				params.Name, params.Arguments = name, raw
				request.Params = &params
			}
		}
		return wrapped(ctx, request, in)
	}
}

type ToolInvokeInput struct {
	Name      string         `json:"name" jsonschema:"Exact MCPshka tool name, e.g. integration_publish_main (see capabilities_bootstrap / tool_resolve)."`
	Arguments map[string]any `json:"arguments,omitempty" jsonschema:"Arguments exactly as the tool's own schema from tool_resolve, including its idempotency_key."`
}

type ToolInvokeResult struct {
	IsError bool     `json:"-"`
	Tool    string   `json:"tool"`
	Output  any      `json:"output,omitempty"`
	Content []string `json:"content,omitempty"`
}

// registerToolInvoke is registered outside addTool: a mutation wrapper around
// the dispatcher would hold the admission gate and a receipt while the target
// takes them again.
func registerToolInvoke(r *toolRegistry) {
	closed := false
	tool := &mcp.Tool{
		Name:        "tool_invoke",
		Description: "Call any MCPshka tool by name when this client's tools/list snapshot lacks it (ChatGPT shows only part of a large catalog). Same authorization, Face ID, retry-key and receipt rules as calling the tool directly; take the exact arguments from tool_resolve. A lost reply is retried with the same arguments and idempotency_key.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed},
	}
	captureCapability[ToolInvokeInput, ToolInvokeResult](r, tool)
	mcp.AddTool(r.server, tool, func(ctx context.Context, req *mcp.CallToolRequest, in ToolInvokeInput) (*mcp.CallToolResult, ToolInvokeResult, error) {
		out, err := r.invoke(invocationContext(ctx, req), in)
		return &mcp.CallToolResult{IsError: out.IsError}, out, err
	})
}

func (r *toolRegistry) invoke(ctx context.Context, in ToolInvokeInput) (ToolInvokeResult, error) {
	if in.Name == "tool_invoke" {
		return ToolInvokeResult{}, errors.New("tool_invoke cannot call itself")
	}
	invoke := r.lookupTool(in.Name).invoke
	if invoke == nil {
		return ToolInvokeResult{}, fmt.Errorf("unknown tool %q; find it with tool_resolve", in.Name)
	}
	res, out, err := invoke(withRoute(ctx, "tool_invoke"), in.Arguments)
	result := ToolInvokeResult{Tool: in.Name, Output: out}
	if res != nil {
		result.IsError = res.IsError
		for _, c := range res.Content {
			if text, ok := c.(*mcp.TextContent); ok {
				result.Content = append(result.Content, text.Text)
			}
		}
	}
	return result, err
}
