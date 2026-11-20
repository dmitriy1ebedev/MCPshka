package hostops

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/hostconfig"
	"mcpshka/internal/systeminfo"
	"mcpshka/internal/tooldef"
)

func RegisterHost(add func(tooldef.Def), d Deps) {
	manager := d.Manager
	makeHostInventory := d.HostInventory
	closed := false

	// MCP-247/248/249: read installed Caddy Face ID and its import state
	// natively. No arbitrary paths, shell commands, raw secrets or writes.
	add(tooldef.New(&mcp.Tool{
		Name: "host_config_inspect",
		Description: "Read-only structured Caddy Face ID/OAuth host-config inventory: exact fixed /etc/caddy files only, symlink/size guards, site binds, route parity, masked unexpected directives, SHA256 and import state. Never returns raw configuration or credentials; does not probe live HTTPS.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, hostconfig.Report, error) {
		out, err := hostconfig.InspectCaddy()
		return nil, out, err
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "host_storage_inventory",
		Description: "Host-wide cached top directories, growth trends and time to disk reserve/full, plus bounded project storage and Git/writer evidence. Inaccessible production, mounts, processes and jobs are explicitly UNKNOWN; never interpreted as disposable.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostStorageInventoryInput) (*mcp.CallToolResult, systeminfo.HostStorageInventory, error) {
		out, err := makeHostInventory(ctx, in.Path)
		return nil, out, err
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "host_housekeeping_plan",
		Description: "Conservative KEEP/REVIEW storage plan with exact zero verified reclaim until process, Docker mounts, jobs, leases and pinned production/rollback evidence are available. Never deletes files.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostStorageInventoryInput) (*mcp.CallToolResult, systeminfo.HostHousekeepingPlan, error) {
		inventory, err := makeHostInventory(ctx, in.Path)
		if err != nil {
			return nil, systeminfo.HostHousekeepingPlan{}, err
		}
		return nil, systeminfo.PlanHostHousekeeping(inventory), nil
	}))

	add(tooldef.New(&mcp.Tool{
		Name:        "host_relocate_plan",
		Description: "Read-only evidence and dependency review for a proposed filesystem relocation. Returns HOLD until fixed source identity, systemd, Docker, Git worktrees, Python environments, jobs and rollback are all verified. Does not move data.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in HostRelocatePlanInput) (*mcp.CallToolResult, systeminfo.HostRelocatePlan, error) {
		out, err := systeminfo.PlanHostRelocate(ctx, manager.Policy(), in.Source, in.Destination)
		return nil, out, err
	}))
}
