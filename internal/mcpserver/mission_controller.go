package mcpserver

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/idempotency"
	"mcpshka/internal/mission"
)

func registerMissionControllerTools(r *toolRegistry, c *mission.Controller, store *idempotency.Store) {
	addTool(r, &mcp.Tool{Name: "mission_preflight", Description: "Check each explicit mission step with capability_preflight and acceptance_status at a clean HEAD/tree. No execution; blockers include next_safe_action.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in mission.Plan) (*mcp.CallToolResult, mission.Preflight, error) {
		out, err := c.Preflight(ctx, in)
		return nil, out, err
	})
	addTool(r, &mcp.Tool{Name: "mission_start", Description: "Persist a bounded mission plan in SQLite, independently of chat. agents_allowed defaults false. Returns the next action; optional workflow_id binds one already approved scope and checkpoints verified acceptance on its durable terminal event. Never launches agents or performs deployment.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in mission.StartInput) (*mcp.CallToolResult, mission.Snapshot, error) {
		out, err := runIdempotent(store, in.IdempotencyKey, "mission_start", in, func() (mission.Snapshot, error) { return c.Start(ctx, in) })
		return nil, out, err
	})
	for _, name := range []string{"mission_resume", "mission_pause", "mission_cancel", "mission_tick"} {
		addTool(r, &mcp.Tool{Name: name, Description: "Update durable mission state. Resume revalidates acceptance at current HEAD/tree and advances the complete proven checkpoint prefix. For a bound workflow, pause stops new stage admission; cancel reconciles the original admitted job and uses only the pinned rollback/finalizer. The current admitted job is not forcibly killed. Controls and deadlines survive restart; cancelled/expired missions cannot resume. A new key is required for each new transition.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in mission.ControlInput) (*mcp.CallToolResult, mission.Snapshot, error) {
			out, err := runIdempotent(store, in.IdempotencyKey, name, in, func() (mission.Snapshot, error) {
				switch name {
				case "mission_pause":
					return c.Pause(in)
				case "mission_cancel":
					return c.Cancel(in)
				case "mission_tick":
					return c.Tick(ctx, in)
				default:
					return c.Resume(ctx, in)
				}
			})
			return nil, out, err
		})
	}
	addTool(r, &mcp.Tool{Name: "mission_report", Description: "Read current Mission, Current step, State, Version, Git HEAD, Passed gates, Pending, Production, Active job, Next action and User action required. Missing production evidence stays UNKNOWN.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in mission.StatusInput) (*mcp.CallToolResult, mission.Summary, error) {
		out, err := c.Report(ctx, in.ID)
		return nil, out, err
	})
}
