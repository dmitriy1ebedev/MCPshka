package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// coreTools is the compact surface for chat clients (/mcp?tools=core).
// ChatGPT keeps the tools/list it fetched when the connector was added and
// handles 250+ tools poorly: after a release it called missing or changed
// tools. A short, stable list plus tool_resolve/tool_invoke reaches every
// tool with the live schema; development itself runs in MCPshka's runner.
var coreTools = []string{
	// discovery and the gateway to every other tool
	"capabilities_bootstrap", "mcpshka_guide", "tool_resolve", "tool_invoke",
	// hand work to MCPshka and watch it
	"roadmap_run", "roadmap_run_status", "roadmap_next", "mission_start", "mission_status",
	"agent_task", "agent_task_status", "agent_task_cancel",
	// state and verdicts
	"project_context", "phase_gate", "health_snapshot", "host_triage",
	"job_status", "job_wait", "job_output",
	// memory shared by every AI
	"knowledge_search", "knowledge_write",
	// Face ID window
	"admin_session_status", "admin_session_prepare",
}

const coreInstructions = "Compact MCPshka surface for chat clients. Do not develop in the chat: hand a task to MCPshka (roadmap_run / mission_start / agent_task) and watch its status. Every other MCPshka tool is reachable with its live schema: tool_resolve(goal) → tool_invoke(name, arguments). " + capabilityInstructions

// newCoreServer exposes coreTools through the same fully wrapped handlers as
// the full server, so authorization, gates, retry keys and receipts are
// identical; a tool missing from the build is simply not listed.
func newCoreServer(r *toolRegistry) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "MCPshka", Version: Version}, &mcp.ServerOptions{Instructions: coreInstructions, HasTools: true})
	for _, name := range coreTools {
		def, ok := r.catalog[name]
		if !ok {
			continue
		}
		tool := *def
		tool.OutputSchema = nil
		if name == "tool_invoke" {
			s.AddTool(&tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				var in ToolInvokeInput
				if err := json.Unmarshal(req.Params.Arguments, &in); err != nil {
					return toolError(err), nil
				}
				out, err := r.invoke(ctx, in)
				return coreResult(nil, out, err), nil
			})
			continue
		}
		invoke, ok := r.invokers[name]
		if !ok {
			continue
		}
		s.AddTool(&tool, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args := map[string]any{}
			if len(req.Params.Arguments) > 0 {
				if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
					return toolError(err), nil
				}
			}
			res, out, err := invoke(ctx, args)
			return coreResult(res, out, err), nil
		})
	}
	return s
}

func coreResult(res *mcp.CallToolResult, out any, err error) *mcp.CallToolResult {
	if err != nil {
		return toolError(err)
	}
	if res == nil {
		res = &mcp.CallToolResult{}
	}
	if len(res.Content) == 0 {
		raw, _ := json.Marshal(out)
		res.Content = []mcp.Content{&mcp.TextContent{Text: string(raw)}}
	}
	return res
}

func toolError(err error) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}
}

// pickServer serves the compact surface when the connector URL asks for it.
func pickServer(full, core *mcp.Server) func(*http.Request) *mcp.Server {
	return func(req *http.Request) *mcp.Server {
		if core != nil && req.URL.Query().Get("tools") == "core" {
			return core
		}
		return full
	}
}
