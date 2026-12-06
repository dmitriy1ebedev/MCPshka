package toolgroup

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/tooldef"
)

// New publishes one schema for sibling operations. Their wrapped invokers
// remain responsible for authorization, admission and durable receipts.
func New(name string, description string, actions map[string]*mcp.Tool, call func(context.Context, string, map[string]any) (*mcp.CallToolResult, any, error)) tooldef.Def {
	closed := false
	selectors := slices.Sorted(maps.Keys(actions))
	schema := &jsonschema.Schema{
		Type: "object",
		Properties: map[string]*jsonschema.Schema{
			"action": {Type: "string", Enum: make([]any, 0, len(actions))},
		},
		Required: []string{"action"},
	}
	tool := &mcp.Tool{
		Name:        name,
		Description: description,
		InputSchema: schema,
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}
	for _, action := range selectors {
		child := actions[action]
		tool.Annotations.ReadOnlyHint = tool.Annotations.ReadOnlyHint && child.Annotations != nil && child.Annotations.ReadOnlyHint
		raw, err := json.Marshal(child.InputSchema)
		if err != nil {
			panic(err)
		}
		var choice jsonschema.Schema
		if err := json.Unmarshal(raw, &choice); err != nil {
			panic(err)
		}
		if choice.Properties == nil {
			choice.Properties = map[string]*jsonschema.Schema{}
		}
		if choice.Properties["action"] != nil && child.Name != "release_apply" {
			panic("group action conflicts with input field: " + child.Name)
		}
		choice.Properties["action"] = &jsonschema.Schema{Type: "string", Enum: []any{action}}
		choice.Required = append(choice.Required, "action")
		choice.Description = child.Description
		schema.OneOf = append(schema.OneOf, &choice)
		schema.Properties["action"].Enum = append(schema.Properties["action"].Enum, action)
		if child.Meta["ui"] != nil {
			tool.Meta = child.Meta
		}
	}
	return tooldef.New(tool, func(ctx context.Context, req *mcp.CallToolRequest, in map[string]any) (*mcp.CallToolResult, any, error) {
		child, args, err := Operation(name, in, actions)
		if err != nil {
			return nil, nil, err
		}
		return call(tooldef.InvocationContext(ctx, req), child, args)
	})
}

func Operation(name string, in map[string]any, actions map[string]*mcp.Tool) (string, map[string]any, error) {
	if actions == nil {
		return name, in, nil
	}
	action, _ := in["action"].(string)
	child := actions[action]
	if child == nil {
		return "", nil, fmt.Errorf("unknown %s action %q; choose an action from tool_resolve", name, action)
	}
	args := maps.Clone(in)
	if child.Name != "release_apply" {
		delete(args, "action")
	}
	return child.Name, args, nil
}

// ForScope keeps only the action schemas a caller can use in discovery.
func ForScope(tool *mcp.Tool, actions map[string]*mcp.Tool, allowed func(*mcp.Tool) bool) *mcp.Tool {
	if len(actions) == 0 {
		return tool
	}
	schema := tool.InputSchema.(*jsonschema.Schema)
	selected := *schema
	selected.OneOf = nil
	selector := &jsonschema.Schema{Type: "string"}
	selected.Properties = map[string]*jsonschema.Schema{"action": selector}
	view := *tool
	hints := *tool.Annotations
	hints.ReadOnlyHint = true
	view.Annotations = &hints
	view.InputSchema = &selected
	for _, choice := range schema.OneOf {
		action := choice.Properties["action"].Enum[0].(string)
		child := actions[action]
		if allowed(child) {
			selected.OneOf = append(selected.OneOf, choice)
			selector.Enum = append(selector.Enum, action)
			hints.ReadOnlyHint = hints.ReadOnlyHint && child.Annotations != nil && child.Annotations.ReadOnlyHint
		}
	}
	return &view
}
