package mcpserver

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/tools/toolgroup"
)

// Grouped operations keep their original internal names for scopes,
// durable receipts and probes. Only the dispatcher is a public MCP tool.
func (r *toolRegistry) registerToolGroups() {
	r.groupActions = map[string]map[string]*mcp.Tool{}
	r.groupChildren = map[string]*mcp.Tool{}
	for name, group := range toolgroup.Groups {
		actions := map[string]*mcp.Tool{}
		for child, tool := range r.catalog {
			if toolgroup.Retired[child] != name {
				continue
			}
			actions[strings.TrimPrefix(child, group.Prefix)] = tool
			r.groupChildren[child] = tool
			delete(r.catalog, child)
			r.server.RemoveTools(child)
		}
		if len(actions) == 0 {
			continue
		}
		r.groupActions[name] = actions
		d := toolgroup.New(name, group.Description, actions, func(ctx context.Context, child string, args map[string]any) (*mcp.CallToolResult, any, error) {
			return r.lookupTool(child).invoke(ctx, args)
		})
		r.catalog[name] = d.Catalog()
		r.tools[name] = r.catalog[name].Annotations.ReadOnlyHint
		r.invokers[name] = toolInvoker(d.Invoker(d.Handler))
		d.Install(r.server, d.Handler)
	}
	r.catalogDirty = true
}
