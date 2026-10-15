package mcpserver

import (
	"context"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/cloudtasks"
	"mcpshka/internal/statestore"
	"os"
)

// Only observational tools are exposed until an authenticated provider adapter,
// admission approval and mutation receipt protocol are proven.
type CloudTaskStatusInput struct {
	ID string `json:"id"`
}
type CloudTaskListInput struct {
	Limit int `json:"limit,omitempty"`
}
type CloudTaskResult struct {
	Found            bool                `json:"found"`
	Receipt          *cloudtasks.Receipt `json:"receipt,omitempty"`
	DispatchEnabled  bool                `json:"dispatch_enabled"`
	DeployAuthorized bool                `json:"deploy_authorized"`
}
type CloudTaskListResult struct {
	Tasks            []cloudtasks.Receipt `json:"tasks"`
	DispatchEnabled  bool                 `json:"dispatch_enabled"`
	DeployAuthorized bool                 `json:"deploy_authorized"`
}

func registerCloudTaskStatus(registry *toolRegistry, db *statestore.DB) {
	closed := false
	addTool(registry, &mcp.Tool{Name: "cloud_task_status", Description: "Read the pinned durable SQLite receipt for a Codex Cloud/Copilot task. UNTRUSTED; no provider request, worker launch, lease or deploy authority.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}},
		func(ctx context.Context, req *mcp.CallToolRequest, in CloudTaskStatusInput) (*mcp.CallToolResult, CloudTaskResult, error) {
			j, e := cloudtasks.New(db)
			if e != nil {
				return nil, CloudTaskResult{}, e
			}
			rec, e := j.Get(in.ID)
			if errors.Is(e, os.ErrNotExist) {
				return nil, CloudTaskResult{Found: false}, nil
			}
			if e != nil {
				return nil, CloudTaskResult{}, e
			}
			return nil, CloudTaskResult{Found: true, Receipt: &rec}, nil
		})
	addTool(registry, &mcp.Tool{Name: "cloud_task_list", Description: "Read bounded durable cloud task receipts, without prompts/credentials and without invoking any provider. Observations remain UNTRUSTED.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}},
		func(ctx context.Context, req *mcp.CallToolRequest, in CloudTaskListInput) (*mcp.CallToolResult, CloudTaskListResult, error) {
			j, e := cloudtasks.New(db)
			if e != nil {
				return nil, CloudTaskListResult{}, e
			}
			if in.Limit == 0 {
				in.Limit = 10
			}
			tasks, e := j.List(in.Limit)
			if e != nil {
				return nil, CloudTaskListResult{}, e
			}
			return nil, CloudTaskListResult{Tasks: tasks}, nil
		})
}
