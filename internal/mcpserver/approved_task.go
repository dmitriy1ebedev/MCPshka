package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/rootbroker"
)

type ApprovedTaskPrepareInput struct {
	rootbroker.ApprovedPlan
	IdempotencyKey string `json:"idempotency_key"`
}

type ApprovedTaskIDInput struct {
	ID             string `json:"id" jsonschema:"32-hex id from approved_task_prepare"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

func approvedCall(ctx context.Context, args ...string) (rootbroker.ApprovedResult, error) {
	var out rootbroker.ApprovedResult
	raw, err := brokerclient.Run(ctx, "approved-task", args...)
	if err != nil {
		return out, err
	}
	return out, json.Unmarshal(raw, &out)
}

func registerApprovedTask(r *toolRegistry) {
	addTool(r, &mcp.Tool{Name: "approved_task_prepare", Description: "Plan one root command for the owner's Face ID: absolute root-owned executable (SHA-256 pinned at prepare), argv without a shell, workdir, writable paths, network yes/no, /dev devices, timeout 10..1800 s. Returns approval_url: give it to the owner (the page shows the generated command line). Then approved_task_execute runs it once in a sandboxed unit. Same idempotency_key returns the same task.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in ApprovedTaskPrepareInput) (*mcp.CallToolResult, rootbroker.ApprovedResult, error) {
		if in.IdempotencyKey == "" {
			return nil, rootbroker.ApprovedResult{}, errors.New("idempotency_key required")
		}
		sum := sha256.Sum256([]byte("approved-task\x00" + in.IdempotencyKey))
		plan, _ := json.Marshal(in.ApprovedPlan)
		out, err := approvedCall(ctx, "prepare", hex.EncodeToString(sum[:16]), string(plan))
		return nil, out, err
	})
	addTool(r, &mcp.Tool{Name: "approved_task_execute", Description: "Run a prepared approved_task once, after the owner confirmed it with Face ID; refuses if the executable or plan changed. Returns RUNNING; poll approved_task_status for exit code and output.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in ApprovedTaskIDInput) (*mcp.CallToolResult, rootbroker.ApprovedResult, error) {
		out, err := approvedCall(ctx, "execute", in.ID)
		return nil, out, err
	})
	addTool(r, &mcp.Tool{Name: "approved_task_status", Description: "State of an approved_task: AWAITING_FACE_ID, RUNNING, DONE or FAILED with exit code and bounded output. Read-only.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in ApprovedTaskIDInput) (*mcp.CallToolResult, rootbroker.ApprovedResult, error) {
		out, err := approvedCall(ctx, "status", in.ID)
		return nil, out, err
	})
}
