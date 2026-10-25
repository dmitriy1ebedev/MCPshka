package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/evidence"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/webos"
)

type WebOSDeployInput struct {
	Path           string `json:"path" jsonschema:"project with webos/install.py, e.g. /root/repos/free-my-tv"`
	IPK            string `json:"ipk" jsonschema:"repo-relative .ipk to install, e.g. go2rtc-webos-pip.ipk; app id and version come from its control file"`
	TVIP           string `json:"tv_ip" jsonschema:"TV IPv4 address (Developer Mode on, key already unlocked once)"`
	ID             string `json:"id,omitempty" jsonschema:"status: task id from webos_deploy"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

type WebOSDeployResult struct {
	Task      rootbroker.ApprovedResult `json:"task"`
	Expected  webos.AppInfo             `json:"expected"`
	OnTV      *webos.AppInfo            `json:"on_tv,omitempty"`
	Confirmed bool                      `json:"confirmed"`
}

func registerWebOSDeploy(r *toolRegistry) {
	addTool(r, &mcp.Tool{Name: "webos_deploy", Description: "Install any webOS IPK of a project (e.g. the go2rtc PiP overlay) on an LG TV through the project's own installer as one approved_task: returns the Face ID approval_url (interpreter, inline code, installer, appinfo and IPK pinned by SHA-256). After the owner approves, run approved_task_execute with task.id, then webos_deploy_status confirms the version read back from the TV.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in WebOSDeployInput) (*mcp.CallToolResult, WebOSDeployResult, error) {
		var out WebOSDeployResult
		plan, want, err := webos.Plan(filepath.Clean(in.Path), in.TVIP, in.IPK)
		if err != nil {
			return nil, out, err
		}
		out.Expected = want
		sum := sha256.Sum256([]byte("webos-deploy\x00" + in.IdempotencyKey))
		raw, _ := json.Marshal(plan)
		out.Task, err = approvedCall(ctx, "prepare", hex.EncodeToString(sum[:16]), string(raw))
		return nil, out, err
	})
	addTool(r, &mcp.Tool{Name: "webos_deploy_status", Description: "State of a webos_deploy task; once DONE, confirmed=true only if the TV itself reports the expected app id and version (recorded as the device gate). Read-only.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in WebOSDeployInput) (*mcp.CallToolResult, WebOSDeployResult, error) {
		var out WebOSDeployResult
		_, want, err := webos.Plan(filepath.Clean(in.Path), in.TVIP, in.IPK)
		if err != nil {
			return nil, out, err
		}
		out.Expected = want
		if out.Task, err = approvedCall(ctx, "status", in.ID); err != nil {
			return nil, out, err
		}
		if out.Task.State == "DONE" || out.Task.State == "FAILED" {
			got, ok := webos.Confirm(out.Task.Output, want)
			out.OnTV, out.Confirmed = &got, ok && out.Task.State == "DONE"
			recordGate(in.Path, "device", out.Confirmed, evidence.Inputs{Version: want.Version, Device: in.TVIP, ArtifactSHA: out.Task.Plan.InputSHAs[filepath.Join(filepath.Clean(in.Path), in.IPK)]}, "webos_deploy", in.ID)
		}
		return nil, out, nil
	})
}
