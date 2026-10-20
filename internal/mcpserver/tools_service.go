package mcpserver

import (
	"context"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/audit"
	"mcpshka/internal/systemdsvc"
	"strings"
	"time"
)

func registerServiceTools(registry *toolRegistry, d *serverDeps) {
	manager := d.manager
	idempotencyStore := d.idempotencyStore
	systemdServices := d.systemdServices
	closed := false
	nonDestructive := false

	addTool(registry, &mcp.Tool{
		Name:        "service_list",
		Description: "Return bounded structured status for all systemd services in the MCPshka read allowlist.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in EmptyInput) (*mcp.CallToolResult, systemdsvc.ListResult, error) {
		out, err := systemdServices.List(ctx)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_dependencies",
		Description: "Return a bounded dependency graph (Requires/Wants/After/Before) for an allowlisted systemd service.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceStatusInput) (*mcp.CallToolResult, systemdsvc.DependencyGraph, error) {
		out, err := systemdServices.Dependencies(ctx, in.Service)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_status",
		Description: "Return bounded structured state for an allowlisted systemd service. Status is read directly with fixed systemctl properties.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceStatusInput) (*mcp.CallToolResult, systemdsvc.Status, error) {
		out, err := systemdServices.Status(ctx, in.Service)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_logs",
		Description: "Return bounded recent journal lines for an allowlisted systemd service. Time, line count and bytes are hard-capped.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceLogsInput) (*mcp.CallToolResult, systemdsvc.Logs, error) {
		since := time.Duration(in.SinceSeconds) * time.Second
		out, err := systemdServices.Logs(ctx, in.Service, since, in.Lines, in.MaxBytes)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "journal_read",
		Description: "Read a bounded page from an allowlisted systemd journal. Initial reads use a capped lookback; follow-up reads use next_cursor.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in JournalReadInput) (*mcp.CallToolResult, systemdsvc.JournalPage, error) {
		since := time.Duration(in.SinceSeconds) * time.Second
		out, err := systemdServices.JournalRead(ctx, in.Service, since, in.Lines, in.MaxBytes, in.Cursor)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_action",
		Description: "Start, stop or restart one explicitly mutation-allowlisted systemd service. MCPshka self-mutation remains reserved for guarded self-deploy. Requires idempotency and emits an audit event.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceActionInput) (*mcp.CallToolResult, systemdsvc.Status, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, systemdsvc.Status{}, errors.New("idempotency_key is required for service_action")
		}
		action := strings.ToLower(strings.TrimSpace(in.Action))
		payload := struct {
			Service string
			Action  string
		}{Service: in.Service, Action: action}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "service_action", payload, func() (systemdsvc.Status, error) {
			return systemdServices.Action(ctx, in.Service, action)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := action + "_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "service_action", Result: result,
				Details: map[string]any{"service": in.Service, "action": action},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "service_restart",
		Description: "Restart one explicitly restart-allowlisted systemd service and return its bounded status. MCPshka self-restart remains reserved for guarded self-deploy.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ServiceRestartInput) (*mcp.CallToolResult, systemdsvc.Status, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, systemdsvc.Status{}, errors.New("idempotency_key is required for service_restart")
		}
		payload := struct {
			Service string
		}{Service: in.Service}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "service_restart", payload, func() (systemdsvc.Status, error) {
			return systemdServices.Restart(ctx, in.Service)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "restart_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "service_restart", Result: result,
				Details: map[string]any{"service": in.Service},
			})
		}
		return nil, out, err
	})
}
