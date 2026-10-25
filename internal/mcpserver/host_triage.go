package mcpserver

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/diagprovider"
	"mcpshka/internal/dockerops"
	"mcpshka/internal/hosttriage"
	"mcpshka/internal/jobs"
	"mcpshka/internal/selfheal"
	"mcpshka/internal/systemdsvc"
)

type HostTriageResult = hosttriage.HostTriageResult

func registerHostTriageTool(registry *toolRegistry, docker *dockerops.Service, services *systemdsvc.Service, manager *jobs.Manager, heal ...*selfheal.Service) {
	closed := false
	addTool(registry, &mcp.Tool{
		Name:        "host_triage",
		Description: "«Разберись»: one read-only pass over the host — unhealthy/exited/restarting containers, inactive allowlisted services, failed systemd units, UNKNOWN MCPshka jobs, pressure per CPU — each with evidence and the exact MCPshka call to fix it (restart where allowlisted). When the host is not healthy it attaches the newest DIAG host investigation (diagnosis) or, if none ran in 15 min, a ready diag_investigation_start (problem kind=diagnosis; its fixed key reuses one run per 10 min). After the fix run DIAG again and diag_compare both runs. Run the actions, then call host_triage again to verify; report what stayed broken.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, HostTriageResult, error) {
		out := hosttriage.Run(ctx, docker, services, manager, heal...)
		hosttriage.AttachDiagnosis(ctx, &out, diagprovider.NewNative(manager))
		return nil, out, nil
	})
}
