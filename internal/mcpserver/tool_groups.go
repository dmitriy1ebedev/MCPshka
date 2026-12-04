package mcpserver

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/tools/toolgroup"
)

var toolGroupDescriptions = map[string]string{
	"codex_queue":   "Preview a pinned Codex task or read durable queue status and pending entries. These actions have no worker or admission effects.",
	"admin":         "Prepare a pinned privileged operation, observe its status, or execute a legacy plan with the owner's Face ID. Select action prepare, status or execute and use its exact fields.",
	"lease_recover": "Review project lease ownership or recover an orphaned, stale, or legacy writer lease. Choose an action. Recovery plans, Face ID and writer fences apply to each action.",
}

// Grouped operations keep their original internal names for scopes,
// durable receipts and probes. Only the dispatcher is a public MCP tool.
func (r *toolRegistry) registerToolGroups() {
	r.groupActions = map[string]map[string]*mcp.Tool{}
	r.groupChildren = map[string]*mcp.Tool{}
	for name, prefix := range toolgroup.Prefixes {
		actions := map[string]*mcp.Tool{}
		for child, tool := range r.catalog {
			action, ok := strings.CutPrefix(child, prefix)
			if !ok {
				continue
			}
			actions[action] = tool
			r.groupChildren[child] = tool
			delete(r.catalog, child)
			r.server.RemoveTools(child)
		}
		if len(actions) == 0 {
			continue
		}
		r.groupActions[name] = actions
		d := toolgroup.New(name, toolGroupDescriptions[name], actions, func(ctx context.Context, child string, args map[string]any) (*mcp.CallToolResult, any, error) {
			return r.lookupTool(child).invoke(ctx, args)
		})
		r.catalog[name] = d.Catalog()
		r.tools[name] = r.catalog[name].Annotations.ReadOnlyHint
		r.invokers[name] = toolInvoker(d.Invoker(d.Handler))
		d.Install(r.server, d.Handler)
	}
	r.catalogDirty = true
}
