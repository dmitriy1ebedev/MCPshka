package mcpserver

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/systeminfo"
)

func registerHostTools(registry *toolRegistry, d *serverDeps) {
	manager := d.manager
	makeHostInventory := d.makeHostInventory
	closed := false

	addTool(registry, &mcp.Tool{
		Name:        "host_storage_inventory",
		Description: "Host-wide cached top directories, growth trends and time to disk reserve/full, plus bounded project storage and Git/writer evidence. Inaccessible production, mounts, processes and jobs are explicitly UNKNOWN; never interpreted as disposable.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostStorageInventoryInput) (*mcp.CallToolResult, systeminfo.HostStorageInventory, error) {
		out, err := makeHostInventory(ctx, in.Path)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "host_housekeeping_plan",
		Description: "Conservative KEEP/REVIEW storage plan with exact zero verified reclaim until process, Docker mounts, jobs, leases and pinned production/rollback evidence are available. Never deletes files.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostStorageInventoryInput) (*mcp.CallToolResult, systeminfo.HostHousekeepingPlan, error) {
		inventory, err := makeHostInventory(ctx, in.Path)
		if err != nil {
			return nil, systeminfo.HostHousekeepingPlan{}, err
		}
		return nil, systeminfo.PlanHostHousekeeping(inventory), nil
	})

	addTool(registry, &mcp.Tool{
		Name:        "host_relocate_plan",
		Description: "Read-only evidence and dependency review for a proposed filesystem relocation. Returns HOLD until fixed source identity, systemd, Docker, Git worktrees, Python environments, jobs and rollback are all verified. Does not move data.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostRelocatePlanInput) (*mcp.CallToolResult, systeminfo.HostRelocatePlan, error) {
		out, err := systeminfo.PlanHostRelocate(ctx, manager.Policy(), in.Source, in.Destination)
		return nil, out, err
	})
}
