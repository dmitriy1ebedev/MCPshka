package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/evidence"
	"mcpshka/internal/pipeline"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/webos"
)

type WebOSDeployInput struct {
	Path           string `json:"path" jsonschema:"project with webos/install.py, e.g. /root/repos/free-my-tv"`
	IPK            string `json:"ipk" jsonschema:"repo-relative .ipk, e.g. out/webos/go2rtc-webos-pip-0.1.0.ipk: taken from the verified project_pipeline package export of HEAD (same artifact path), else from the repo; app id and version come from its control file"`
	AllowDowngrade bool   `json:"allow_downgrade,omitempty" jsonschema:"owner asked to install an older version over a newer one; pinned into the Face ID plan"`
	TVIP           string `json:"tv_ip" jsonschema:"TV IPv4 address (Developer Mode on, key already unlocked once)"`
	ID             string `json:"id,omitempty" jsonschema:"status: task id from webos_deploy"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
}

type WebOSDeployResult struct {
	Task      rootbroker.ApprovedResult `json:"task"`
	Expected  webos.AppInfo             `json:"expected"`
	OnTV      *webos.AppInfo            `json:"on_tv,omitempty"`
	Confirmed bool                      `json:"confirmed"`
	Source    string                    `json:"source,omitempty"`
}

// pipelineExports is where project_pipeline keeps sealed package exports.
var pipelineExports = "/var/lib/mcpshka/pipeline"

// webosPackage prefers the sealed pipeline export of the repo's HEAD over a
// loose repo file: a build left in the store must install without a manual
// copy (14.11: G5 IPK built, webos_deploy saw only the repo).
func webosPackage(repo, ipk string) (string, string, error) {
	head, gerr := exec.Command("git", "-C", repo, "rev-parse", "HEAD").Output()
	h := strings.TrimSpace(string(head))
	var perr error = gerr
	if gerr == nil {
		file, m, err := pipeline.PackagedArtifact(pipelineExports, repo, h, filepath.Clean(ipk))
		if err == nil {
			return file, "project_pipeline package of " + m.HEAD[:12] + " (job " + m.JobID + ")", nil
		}
		perr = err
	}
	pkg := filepath.Join(repo, ipk)
	if _, err := os.Stat(pkg); err == nil {
		return pkg, "repo file", nil
	}
	return "", "", fmt.Errorf("%s: not in the repo and no verified package export of HEAD %s (%v); next: project_pipeline path=%s stages=[package], then webos_deploy with the same ipk", ipk, h, perr, repo)
}

func registerWebOSDeploy(r *toolRegistry) {
	addTool(r, &mcp.Tool{Name: "webos_deploy", Description: "Install any webOS IPK of a project (e.g. the go2rtc PiP overlay) on an LG TV through the project's own installer as one approved_task: returns the Face ID approval_url (interpreter, inline code, installer, appinfo and IPK pinned by SHA-256). After the owner approves, run approved_task_execute with task.id, then webos_deploy_status confirms the version read back from the TV.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false}}, func(ctx context.Context, req *mcp.CallToolRequest, in WebOSDeployInput) (*mcp.CallToolResult, WebOSDeployResult, error) {
		var out WebOSDeployResult
		repo := filepath.Clean(in.Path)
		pkg, source, err := webosPackage(repo, in.IPK)
		if err != nil {
			return nil, out, err
		}
		plan, want, err := webos.PlanFrom(repo, in.TVIP, in.IPK, pkg, in.AllowDowngrade)
		if err != nil {
			return nil, out, err
		}
		out.Expected, out.Source = want, source
		sum := sha256.Sum256([]byte("webos-deploy\x00" + in.IdempotencyKey))
		raw, _ := json.Marshal(plan)
		out.Task, err = approvedCall(ctx, "prepare", hex.EncodeToString(sum[:16]), string(raw))
		return nil, out, err
	})
	addTool(r, &mcp.Tool{Name: "webos_deploy_status", Description: "State of a webos_deploy task; once DONE, confirmed=true only if the TV itself reports the expected app id and version (recorded as the device gate). Read-only.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, in WebOSDeployInput) (*mcp.CallToolResult, WebOSDeployResult, error) {
		var out WebOSDeployResult
		var err error
		if out.Task, err = approvedCall(ctx, "status", in.ID); err != nil {
			return nil, out, err
		}
		// The approved plan pinned the IPK; its control file names the app.
		var pkg string
		for _, p := range out.Task.Plan.Inputs {
			if strings.HasSuffix(p, ".ipk") {
				pkg = p
			}
		}
		want, err := webos.IPKInfo(pkg)
		if err != nil {
			return nil, out, err
		}
		out.Expected = want
		if out.Task.State == "DONE" || out.Task.State == "FAILED" {
			got, ok := webos.Confirm(out.Task.Output, want)
			out.OnTV, out.Confirmed = &got, ok && out.Task.State == "DONE"
			recordGate(in.Path, "device", out.Confirmed, evidence.Inputs{Version: want.Version, Device: in.TVIP, ArtifactSHA: out.Task.Plan.InputSHAs[pkg]}, "webos_deploy", in.ID)
		}
		return nil, out, nil
	})
}
