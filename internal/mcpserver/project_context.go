package mcpserver

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectctx"
	"mcpshka/internal/tooldef"
)

// The evidence lives in internal/projectctx; mcpserver registers the tool.
type (
	ProjectContextInput = projectctx.Input
	ProjectClaim        = projectctx.Claim
	ProjectContext      = projectctx.Context
)

func projectContext(ctx context.Context, m *jobs.Manager, in ProjectContextInput) (ProjectContext, error) {
	return projectctx.Build(ctx, m, in, issueStore(), Version)
}

var projectContextSchema = func() *jsonschema.Schema {
	schema := tooldef.Schema[ProjectContext](nil, false).(*jsonschema.Schema)
	schema.Required = []string{"git", "lease", "jobs"}
	return schema
}()

func registerProjectContext(r *toolRegistry, m *jobs.Manager) {
	addTool(r, &mcp.Tool{Name: "project_context", OutputSchema: projectContextSchema, Description: "Read-only handoff with Git, writer lease, jobs, last step and next action. MCPshka projects and detail=true also report ROADMAP, claims, deployment and project capabilities.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in ProjectContextInput) (*mcp.CallToolResult, ProjectContext, error) {
		out, err := projectContext(ctx, m, in)
		return nil, out, err
	})
}

func projectContextCompat(ctx context.Context, m *jobs.Manager, in ExecStartInput) (jobs.Snapshot, error) {
	if len(in.Env) != 0 || in.ApprovalToken != "" || in.PlanHash != "" || len(in.Args) < 2 || len(in.Args) > 3 {
		return jobs.Snapshot{}, errors.New("project-context requires PATH [ROADMAP_SHA] and no overrides")
	}
	request := ProjectContextInput{Path: in.Args[1], Detail: true}
	if len(in.Args) == 3 {
		request.ExpectedRoadmapSHA = in.Args[2]
	}
	out, err := projectContext(ctx, m, request)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return jobs.Snapshot{}, err
	}
	return m.StoreReceipt(in.Command, in.Args, in.Workdir, string(raw))
}
