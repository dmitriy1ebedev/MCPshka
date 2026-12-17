package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/tools/capabilities"
)

type CapabilityDenied = capabilities.CapabilityDenied
type CapabilityInventoryInput = capabilities.CapabilityInventoryInput

func (r *toolRegistry) capabilityDenial(ctx context.Context, t *mcp.Tool) *CapabilityDenied {
	return capabilities.Denial(ctx, t, r.groupActions[t.Name], authorizeTool)
}

func (r *toolRegistry) deniedInventorySnapshot(ctx context.Context, in CapabilityInventoryInput, view registrySnapshot) (capabilities.CapabilityInventory, error) {
	return capabilities.Inventory(in, view.names(), func(name string) *CapabilityDenied {
		return r.capabilityDenial(ctx, view.catalog[name])
	})
}

func registerCapabilityInventory(r *toolRegistry) {
	addTool(r, &mcp.Tool{Name: "capability_inventory", Description: "Page through unauthorized tool names, reason codes, narrow required permissions and safe next actions. No denied schemas, secrets or execution authority.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, _ *mcp.CallToolRequest, in CapabilityInventoryInput) (*mcp.CallToolResult, capabilities.CapabilityInventory, error) {
		out, err := r.deniedInventorySnapshot(ctx, in, r.snapshotRegistry())
		return nil, out, err
	})
}
