package mcpserver

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
	"mcpshka/internal/roadmapnext"
	"mcpshka/internal/roadmaprun"
)

type RoadmapNextResult struct {
	Root    string           `json:"root"`
	Roadmap string           `json:"roadmap"`
	Next    roadmapnext.Item `json:"next"`
}

type RoadmapRunInput struct {
	AllowedAgents  []string `json:"allowed_agents" jsonschema:"Only agents explicitly authorized by the owner for this task. Required: codex, claude, or both. Never infer consent from quotas or a general development request."`
	Goal           string   `json:"goal,omitempty" jsonschema:"Arbitrary task (1..3072 UTF-8 bytes). Omit for ROADMAP phases."`
	SessionID      string   `json:"admin_session_id" jsonschema:"Active Face ID window covering this run."`
	Path           string   `json:"path" jsonschema:"Repository to develop (immediate /root/repos/<name>)."`
	MaxPhases      int      `json:"max_phases,omitempty" jsonschema:"Stop after this many phases pass (default 5, max 62)."`
	Hours          int      `json:"hours,omitempty" jsonschema:"Whole-run time budget in hours (default 8, max 24)."`
	IdempotencyKey string   `json:"idempotency_key" jsonschema:"Required retry key."`
}

type RoadmapRunStatusInput struct {
	ID   string `json:"id,omitempty" jsonschema:"Run id from roadmap_run; omit to list recent runs."`
	Path string `json:"path,omitempty" jsonschema:"Optional repository filter for the list."`
}

type RoadmapRunStatusResult struct {
	Run       *roadmaprun.Journal  `json:"run,omitempty"`
	Runs      []roadmaprun.Journal `json:"runs,omitempty"`
	Truncated bool                 `json:"truncated,omitempty"`
}

func registerRoadmapTools(r *toolRegistry, manager *jobs.Manager) {
	closed, nonDestructive := false, false
	git := gitops.New(manager.Policy())
	addTool(r, &mcp.Tool{
		Name:        "roadmap_next",
		Description: "The next unfinished item of any project's ROADMAP (DIAG-style Pxx sections or numbered [ ]/[-]/[x] queues): id, title, open entries, acceptance line. Reads the main checkout's ROADMAP for worktrees.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectProfileInput) (*mcp.CallToolResult, RoadmapNextResult, error) {
		root, err := git.RepoRoot(in.Path)
		if err != nil {
			return nil, RoadmapNextResult{}, err
		}
		path := roadmaprun.MainRoadmap(root)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, RoadmapNextResult{}, err
		}
		it, err := roadmapnext.Next(string(raw))
		return nil, RoadmapNextResult{Root: root, Roadmap: path, Next: it}, err
	})
	addTool(r, &mcp.Tool{
		Name:        "roadmap_run",
		Description: "Start an arbitrary goal+path task (or ROADMAP phases when goal omitted) in MCPshka's own runner for a repository under the active Face ID window. It takes each next ROADMAP item, has Codex or Claude Code implement it with the MCPshka rules (an agent at its usage limit is skipped until its reset) (lease, sealed project_test, phase_gate), checks phase_gate itself, retries once with the blocker and stops on a real blocker, the time budget or max_phases; it waits for a quota reset only when every agent is exhausted. Read the journal with roadmap_run_status in the morning.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in RoadmapRunInput) (*mcp.CallToolResult, map[string]any, error) {
		if _, err := roadmaprun.ParseAllowedAgents("agents:" + strings.Join(in.AllowedAgents, ",")); err != nil {
			return nil, nil, err
		}
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, nil, err
		}
		if in.MaxPhases == 0 {
			in.MaxPhases = 5
		}
		if in.Hours == 0 {
			in.Hours = 8
		}
		args := []string{"roadmap-run", in.SessionID, owner, filepath.Clean(in.Path), strconv.Itoa(in.MaxPhases), strconv.Itoa(in.Hours)}
		if in.Goal != "" {
			goal, err := roadmaprun.EncodeGoal(in.Goal)
			if err != nil {
				return nil, nil, err
			}
			args = append(args, goal)
		}
		args = append(args, "agents:"+strings.Join(in.AllowedAgents, ","))
		out, err := runIdempotent(r.store, in.IdempotencyKey, "roadmap_run", in, func() (map[string]any, error) {
			return runAdminSession[map[string]any](ctx, args...)
		})
		return nil, out, err
	})
	addTool(r, &mcp.Tool{
		Name:        "roadmap_run_status",
		Description: "Read-only global status: active and latest runs across all projects, goal, current phase, agent, step, last job/gate, blocker and next_action. Without id/path shows all projects; id returns details. Truncated or interrupted evidence never grants ownership.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in RoadmapRunStatusInput) (*mcp.CallToolResult, RoadmapRunStatusResult, error) {
		if in.ID != "" {
			if strings.ContainsAny(in.ID, "/\\") || len(in.ID) > 128 {
				return nil, RoadmapRunStatusResult{}, errors.New("invalid run id")
			}
			j, err := roadmaprun.ReadJournal(filepath.Join(roadmaprun.StateDir, in.ID+".json"), hostBootTime())
			if err != nil {
				return nil, RoadmapRunStatusResult{}, err
			}
			return nil, RoadmapRunStatusResult{Run: &j}, nil
		}
		runs, truncated, err := roadmaprun.Recent(in.Path, hostBootTime())
		return nil, RoadmapRunStatusResult{Runs: runs, Truncated: truncated}, err
	})
}
