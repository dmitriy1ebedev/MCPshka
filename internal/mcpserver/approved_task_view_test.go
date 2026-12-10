package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// 27.10: admin_coverage(approved_task_execute) said approval_grant and
// pointed at mutation_approval_request; the task has its own Face ID.
func TestCoverageNamesPlanFaceIDForApprovedTask(t *testing.T) {
	child := &mcp.Tool{Name: "approved_task_execute"}
	r := &toolRegistry{groupActions: map[string]map[string]*mcp.Tool{"admin": {"execute": child}}, groupChildren: map[string]*mcp.Tool{child.Name: child}}
	out, err := r.coverage(context.Background(), AdminCoverageInput{Tool: "admin", Arguments: map[string]any{"action": "execute"}, SessionID: "x"})
	if err != nil || out.Needs != "plan_face_id" || out.Covered || strings.Contains(out.Action, "mutation_approval_request") || !strings.Contains(out.Action, "same idempotency_key") {
		t.Fatalf("%+v %v", out, err)
	}
}
