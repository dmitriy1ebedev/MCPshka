package mcpserver

import (
	"context"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/audit"
	"mcpshka/internal/dockerlogs"
	"mcpshka/internal/dockerops"
	"strings"
)

func registerDockerTools(registry *toolRegistry, d *serverDeps) {
	manager := d.manager
	idempotencyStore := d.idempotencyStore
	dockerService := d.dockerService
	closed := false
	nonDestructive := false

	addTool(registry, &mcp.Tool{
		Name:        "docker_list",
		Description: "List Docker containers with bounded entries and compact state fields.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerListInput) (*mcp.CallToolResult, dockerops.ListResult, error) {
		out, err := dockerService.List(ctx, in.MaxEntries)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_status",
		Description: "Return compact Docker state and health for one validated container name.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerContainerInput) (*mcp.CallToolResult, dockerops.Status, error) {
		out, err := dockerService.Status(ctx, in.Container)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_inspect",
		Description: "Return bounded container metadata including restart policy, Compose project/service labels, networks and mount destinations.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerContainerInput) (*mcp.CallToolResult, dockerops.Inspect, error) {
		out, err := dockerService.Inspect(ctx, in.Container)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_resources",
		Description: "Return one bounded no-stream Docker resource snapshot for a validated container.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerContainerInput) (*mcp.CallToolResult, dockerops.Resources, error) {
		out, err := dockerService.Resources(ctx, in.Container)
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_logs",
		Description: "Read a bounded Docker log page with since/cursor continuation, component and level filters. Oversized records are truncated, never included in tool errors.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerLogsInput) (*mcp.CallToolResult, dockerops.Logs, error) {
		out, err := dockerService.LogsPage(ctx, dockerlogs.Query{Container: in.Container, SinceSeconds: in.SinceSeconds, Since: in.Since, Cursor: in.Cursor, Component: in.Component, Level: in.Level, Lines: in.Lines, MaxBytes: in.MaxBytes})
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_action",
		Description: "Start, stop or restart one explicitly mutation-allowlisted Docker container. Mutations are serialized, destructive operations such as remove/kill are not exposed, and idempotency is required.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerActionInput) (*mcp.CallToolResult, dockerops.Status, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, dockerops.Status{}, errors.New("idempotency_key is required for docker_action")
		}
		action := strings.ToLower(strings.TrimSpace(in.Action))
		payload := struct {
			Container string
			Action    string
		}{Container: in.Container, Action: action}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "docker_action", payload, func() (dockerops.Status, error) {
			return dockerService.Action(ctx, in.Container, action)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := action + "_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "docker_action", Result: result,
				Details: map[string]any{"container": in.Container, "action": action},
			})
		}
		return nil, out, err
	})

	addTool(registry, &mcp.Tool{
		Name:        "docker_restart",
		Description: "Restart one explicitly restart-allowlisted Docker container and return compact state. Requires idempotency.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in DockerRestartInput) (*mcp.CallToolResult, dockerops.Status, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" {
			return nil, dockerops.Status{}, errors.New("idempotency_key is required for docker_restart")
		}
		payload := struct {
			Container string
		}{Container: in.Container}
		out, err := runIdempotent(idempotencyStore, in.IdempotencyKey, "docker_restart", payload, func() (dockerops.Status, error) {
			return dockerService.Restart(ctx, in.Container)
		})
		if logger := manager.AuditLogger(); logger != nil {
			result := "restart_ok"
			if err != nil {
				result = err.Error()
			}
			_ = logger.Log(audit.Event{
				Type: "docker_restart", Result: result,
				Details: map[string]any{"container": in.Container},
			})
		}
		return nil, out, err
	})
}
