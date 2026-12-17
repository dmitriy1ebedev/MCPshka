package mcpserver

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/tools/adminops"
)

type InteractiveFenceRepairInput struct {
	Path           string                                  `json:"path"`
	SessionID      string                                  `json:"session_id"`
	Plan           projectlease.InteractiveFenceRepairPlan `json:"plan"`
	IdempotencyKey string                                  `json:"idempotency_key"`
}

func registerInteractiveFenceRepairTools(r *toolRegistry, manager *jobs.Manager) {
	closed := false
	addTool(r, &mcp.Tool{Name: "project_lease_admin_fence_preview", Description: "Inspect an immediate /root/repos repository's interactive fence under the authenticated owner's Face ID grant. Return exact repair pins or service-owned state; no ownership change or lease transfer.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in AdminLegacyLeasePreviewInput) (*mcp.CallToolResult, rootbroker.InteractiveFencePreview, error) {
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, rootbroker.InteractiveFencePreview{}, err
		}
		out, err := runAdminSession[rootbroker.InteractiveFencePreview](ctx, "preview-interactive-fence", in.SessionID, owner, in.Path)
		return nil, out, err
	})
	addTool(r, &mcp.Tool{Name: "project_lease_admin_fence_repair", Description: "Repair only a pinned root-owned empty interactive fence for an idle immediate /root/repos repository, preserving its inode and flock. Active owner-bound Face ID grant, lease-absent writer gate, durable journal and stopped-writer proof are required. UNKNOWN requires exact reconciliation; never removes a lock or takes over a lease.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, _ *mcp.CallToolRequest, in InteractiveFenceRepairInput) (*mcp.CallToolResult, projectlease.InteractiveFenceRepairResult, error) {
		var out projectlease.InteractiveFenceRepairResult
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, out, err
		}
		if in.IdempotencyKey == "" || in.Path != in.Plan.Path || in.Plan.Authorization != "" {
			return nil, out, errors.New("exact pinned repair scope and retry key required")
		}
		raw, err := json.Marshal(in.Plan)
		if err != nil {
			return nil, out, err
		}
		err = manager.WithIdleProject(in.Path, func() error {
			var e error
			out, e = runAdminSession[projectlease.InteractiveFenceRepairResult](ctx, "repair-interactive-fence", in.SessionID, owner, string(raw))
			return e
		})
		return nil, out, err
	})
}

func registerStaleLeaseTools(r *toolRegistry, manager *jobs.Manager) {
	adminops.RegisterStaleLease(r.install, manager.WithIdleProject)
}
