package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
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
	SessionID      string `json:"admin_session_id" jsonschema:"Active Face ID window covering this run."`
	Path           string `json:"path" jsonschema:"Repository to develop (immediate /root/repos/<name>)."`
	MaxPhases      int    `json:"max_phases,omitempty" jsonschema:"Stop after this many phases pass (default 5, max 62)."`
	Hours          int    `json:"hours,omitempty" jsonschema:"Whole-run time budget in hours (default 8, max 24)."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type RoadmapRunStatusInput struct {
	ID   string `json:"id,omitempty" jsonschema:"Run id from roadmap_run; omit to list recent runs."`
	Path string `json:"path,omitempty" jsonschema:"Optional repository filter for the list."`
}

type RoadmapRunStatusResult struct {
	Run  *roadmaprun.Journal  `json:"run,omitempty"`
	Runs []roadmaprun.Journal `json:"runs,omitempty"`
}

func readJournal(path string) (roadmaprun.Journal, error) {
	var j roadmaprun.Journal
	raw, err := os.ReadFile(path)
	if err != nil {
		return j, err
	}
	if len(raw) > 1<<20 {
		return j, errors.New("journal exceeds 1 MiB")
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return j, err
	}
	return roadmaprun.MarkInterrupted(j, hostBootTime()), nil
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
		Description: "Night mode: start MCPshka's own runner for a repository under the active Face ID window. It takes each next ROADMAP item, has Codex or Claude Code implement it with the MCPshka rules (an agent at its usage limit is skipped until its reset) (lease, sealed project_test, phase_gate), checks phase_gate itself, retries once with the blocker and stops on a real blocker, the time budget or max_phases; it waits for a quota reset only when every agent is exhausted. Read the journal with roadmap_run_status in the morning.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in RoadmapRunInput) (*mcp.CallToolResult, map[string]any, error) {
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
		out, err := runIdempotent(r.store, in.IdempotencyKey, "roadmap_run", in, func() (map[string]any, error) {
			return runAdminSession[map[string]any](ctx, "roadmap-run", in.SessionID, owner, filepath.Clean(in.Path), strconv.Itoa(in.MaxPhases), strconv.Itoa(in.Hours))
		})
		return nil, out, err
	})
	addTool(r, &mcp.Tool{
		Name:        "roadmap_run_status",
		Description: "Journal of a night run (phases, verdicts, heads, notes, stop reason) — the morning report; without id lists recent runs.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in RoadmapRunStatusInput) (*mcp.CallToolResult, RoadmapRunStatusResult, error) {
		if in.ID != "" {
			if strings.ContainsAny(in.ID, "/\\") || len(in.ID) > 128 {
				return nil, RoadmapRunStatusResult{}, errors.New("invalid run id")
			}
			j, err := readJournal(filepath.Join(roadmaprun.StateDir, in.ID+".json"))
			if err != nil {
				return nil, RoadmapRunStatusResult{}, err
			}
			return nil, RoadmapRunStatusResult{Run: &j}, nil
		}
		names, _ := filepath.Glob(filepath.Join(roadmaprun.StateDir, "*.json"))
		var runs []roadmaprun.Journal
		for _, n := range names {
			if j, err := readJournal(n); err == nil && (in.Path == "" || j.Path == filepath.Clean(in.Path)) {
				j.Phases = nil // the list stays compact; read one run for details
				runs = append(runs, j)
			}
		}
		sort.Slice(runs, func(i, j int) bool { return runs[i].StartedAt.After(runs[j].StartedAt) })
		if len(runs) > 20 {
			runs = runs[:20]
		}
		return nil, RoadmapRunStatusResult{Runs: runs}, nil
	})
}
