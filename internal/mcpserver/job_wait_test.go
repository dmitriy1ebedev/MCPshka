package mcpserver

import (
	"context"
	"encoding/json"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/jobs"
	"mcpshka/internal/policy"
	"mcpshka/internal/tools/processtools"
	"strings"
	"testing"
	"time"
)

func TestJobWaitTool(t *testing.T) {
	root := t.TempDir()
	m, err := jobs.New(t.TempDir(), &policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(time.Second)
	client := uploadClient(t, m, "wait-test", "operator")
	receipt, err := m.StoreReceipt("fixture", nil, root, strings.Repeat("x", 4096)+"END")
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "job_wait", Arguments: map[string]any{"job_id": receipt.ID, "timeout_seconds": 1}})
	if err != nil || res.IsError {
		t.Fatalf("wait: %v %+v", err, res)
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out processtools.JobWaitResult
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Status["id"] != receipt.ID || len(out.Stdout)+len(out.Stderr) > 2048 || !strings.HasSuffix(out.Stdout, "END") {
		t.Fatalf("bad wait result: %+v", out)
	}
	res, err = client.CallTool(context.Background(), &mcp.CallToolParams{Name: "job_wait", Arguments: map[string]any{"job_id": receipt.ID, "timeout_seconds": -1}})
	if err == nil && !res.IsError {
		t.Fatal("accepted timeout -1")
	}
	// MCP-117: a long wait is clamped to 45 s, not refused as a blocker.
	if res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "job_wait", Arguments: map[string]any{"job_id": receipt.ID, "timeout_seconds": 900}}); err != nil || res.IsError {
		t.Fatalf("refused timeout 900: %v %+v", err, res)
	}
}
