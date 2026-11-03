package mcpserver

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/healthlayer"
	"mcpshka/internal/portal"
)

type OwnerPortalResult struct {
	Indicators []portal.Indicator `json:"indicators"`
	Links      []portal.Link      `json:"links"`
	CapturedAt time.Time          `json:"captured_at"`
}

// MCP-072/078: one-screen owner readiness and valid entry links.
func registerOwnerPortal(r *toolRegistry, collector *healthlayer.Collector) {
	closed := false
	addTool(r, &mcp.Tool{
		Name:        "owner_portal",
		Description: "Owner's one-screen readiness for the phone (готовность одним экраном, ссылки портала): up to 8 indicators READY/DEGRADED/BLOCKED/UNKNOWN (tunnel, MCP API, broker, jobs, storage, knowledge, LANE, providers) with the next tool for each non-ready one, plus valid entry links (Funnel/Tailnet) without tokens. Missing evidence stays UNKNOWN. Read-only.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, OwnerPortalResult, error) {
		out := OwnerPortalResult{CapturedAt: time.Now().UTC()}
		var sources []portal.SourceState
		if collector != nil {
			if rep, err := collector.Read(ctx); err == nil {
				for _, it := range rep.Items {
					sources = append(sources, portal.SourceState{Name: it.Name, State: it.State})
				}
				out.CapturedAt = rep.CapturedAt
			}
		}
		out.Indicators = portal.Indicators(sources)
		out.Links = portal.Links(ctx)
		return nil, out, nil
	})
}
