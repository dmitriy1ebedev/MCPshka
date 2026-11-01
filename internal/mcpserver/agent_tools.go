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
	"mcpshka/internal/systeminfo"
)

// hostBootTime is swapped by tests.
var hostBootTime = systeminfo.BootTime

type AgentTaskInput struct {
	SessionID      string `json:"admin_session_id" jsonschema:"Active Face ID window."`
	Agent          string `json:"agent" jsonschema:"codex or claude — the agent that should do the work."`
	Path           string `json:"path" jsonschema:"Repository the agent works in (immediate /root/repos/<name>)."`
	Prompt         string `json:"prompt,omitempty" jsonschema:"Self-contained task (up to 64 KiB): goal, files, acceptance; the agent starts with no prior context. With resume_of: optional addition."`
	ResumeOf       string `json:"resume_of,omitempty" jsonschema:"Id of an interrupted, failed, unknown (own unit is probed first) or unscheduled quota task (agent_task_status) to continue: its prompt is reused with an instruction to finish the uncommitted work."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type AgentTaskCancelInput struct {
	SessionID      string `json:"admin_session_id" jsonschema:"Active Face ID window."`
	ID             string `json:"id" jsonschema:"Task id from agent_task."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type AgentTaskStatusInput struct {
	ID string `json:"id" jsonschema:"Task id from agent_task."`
}

func registerAgentTools(r *toolRegistry) {
	closed, nonDestructive := false, false
	addTool(r, &mcp.Tool{
		Name:        "agent_task",
		Description: "Delegate one self-contained task to another coding agent on the host — Codex CLI or Claude Code — under the active Face ID window. Both reach the same MCPshka tools, so Codex can hand work to Claude Code and vice versa (for example when one hits its usage limit). Poll agent_task_status; state quota carries reset_at and resume_at: the runner resumes automatically after a known reset within its budget, with resumed_by linking the successor. Unknown resets require provider evidence. resume_of continues an interrupted or unscheduled quota task.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in AgentTaskInput) (*mcp.CallToolResult, map[string]any, error) {
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, nil, err
		}
		if in.Agent != agents.Codex && in.Agent != agents.Claude {
			return nil, nil, errors.New("agent must be codex or claude")
		}
		prompt := in.Prompt
		if in.ResumeOf != "" {
			prev, err := agents.ReadTask(in.ResumeOf)
			if err != nil {
				return nil, nil, err
			}
			prev = agents.MarkInterrupted(prev, hostBootTime())
			if err := agents.CheckResume(ctx, prev); err != nil {
				return nil, nil, err
			}
			if prev.Path != filepath.Clean(in.Path) {
				return nil, nil, errors.New("resume_of belongs to " + prev.Path + "; resume it in the same repository")
			}
			original, err := agents.ReadPrompt(in.ResumeOf)
			if err != nil {
				return nil, nil, err
			}
			if prompt, err = agents.ResumePrompt(prev, original, in.Prompt); err != nil {
				return nil, nil, err
			}
		}
		if len(prompt) == 0 || len(prompt) > 64<<10 {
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
			if err := os.WriteFile(filepath.Join(agents.TaskDir, id+".prompt"), []byte(prompt), 0640); err != nil {
				return nil, err
			}
			return runAdminSession[map[string]any](ctx, "agent-task", in.SessionID, owner, id, in.Agent, filepath.Clean(in.Path))
		})
		return nil, out, err
	})
	addTool(r, &mcp.Tool{
		Name:        "agent_task_status",
		Description: "State of a delegated agent task: QUEUED (reason and position in the host heavy-task queue), running, done, failed, quota (with reset time) unknown (reconcile its unit before any resume) or interrupted (killed by a host reboot; next_action says how to resume), plus the output tail.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in AgentTaskStatusInput) (*mcp.CallToolResult, agents.Task, error) {
		t, err := agents.ReadTask(in.ID)
		return nil, agents.MarkInterrupted(t, hostBootTime()), err
	})
	addTool(r, &mcp.Tool{
		Name:        "agent_task_cancel",
		Description: "Stop one delegated agent task (running, queued, waiting for quota resume or UNKNOWN) under the active Face ID window. Root stops its runner and attempt units and records state cancelled only after both are observed ended; otherwise nothing changes and the error says UNKNOWN/HOLD. Committed or uncommitted work stays in the repository; inspect git before agent_task resume_of. A finished task is returned unchanged.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in AgentTaskCancelInput) (*mcp.CallToolResult, map[string]any, error) {
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, nil, err
		}
		if !agents.ValidTaskID(in.ID) {
			return nil, nil, errors.New("invalid task id")
		}
		out, err := runIdempotent(r.store, in.IdempotencyKey, "agent_task_cancel", in, func() (map[string]any, error) {
			return runAdminSession[map[string]any](ctx, "agent-task-cancel", in.SessionID, owner, in.ID)
		})
		return nil, out, err
	})
}
