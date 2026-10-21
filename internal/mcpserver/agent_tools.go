package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/agents"
)

type AgentTaskInput struct {
	SessionID      string `json:"admin_session_id" jsonschema:"Active Face ID window."`
	Agent          string `json:"agent" jsonschema:"codex or claude — the agent that should do the work."`
	Path           string `json:"path" jsonschema:"Repository the agent works in (immediate /root/repos/<name>)."`
	Prompt         string `json:"prompt" jsonschema:"Self-contained task (up to 64 KiB): goal, files, acceptance; the agent starts with no prior context."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type AgentTaskStatusInput struct {
	ID string `json:"id" jsonschema:"Task id from agent_task."`
}

func registerAgentTools(r *toolRegistry) {
	closed, nonDestructive := false, false
	addTool(r, &mcp.Tool{
		Name:        "agent_task",
		Description: "Delegate one self-contained task to another coding agent on the host — Codex CLI or Claude Code — under the active Face ID window. Both reach the same MCPshka tools, so Codex can hand work to Claude Code and vice versa (for example when one hits its usage limit). Poll agent_task_status; state quota carries the reset time.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in AgentTaskInput) (*mcp.CallToolResult, map[string]any, error) {
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, nil, err
		}
		if in.Agent != agents.Codex && in.Agent != agents.Claude {
			return nil, nil, errors.New("agent must be codex or claude")
		}
		if len(in.Prompt) == 0 || len(in.Prompt) > 64<<10 {
			return nil, nil, errors.New("prompt must be 1..65536 bytes")
		}
		out, err := runIdempotent(r.store, in.IdempotencyKey, "agent_task", in, func() (map[string]any, error) {
			raw := make([]byte, 8)
			if _, err := rand.Read(raw); err != nil {
				return nil, err
			}
			id := hex.EncodeToString(raw)
			if err := os.MkdirAll(agents.TaskDir, 0750); err != nil {
				return nil, err
			}
			if err := os.WriteFile(filepath.Join(agents.TaskDir, id+".prompt"), []byte(in.Prompt), 0640); err != nil {
				return nil, err
			}
			return runAdminSession[map[string]any](ctx, "agent-task", in.SessionID, owner, id, in.Agent, filepath.Clean(in.Path))
		})
		return nil, out, err
	})
	addTool(r, &mcp.Tool{
		Name:        "agent_task_status",
		Description: "State of a delegated agent task: running, done, failed or quota (with reset time), plus the output tail.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in AgentTaskStatusInput) (*mcp.CallToolResult, agents.Task, error) {
		t, err := agents.ReadTask(in.ID)
		return nil, t, err
	})
}
