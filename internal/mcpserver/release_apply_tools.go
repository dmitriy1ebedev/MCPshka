package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var releaseApplyVersion = regexp.MustCompile(`^0\.[0-9]{1,4}\.[0-9]{1,6}$`)

type ReleaseApplyInput struct {
	SessionID      string `json:"admin_session_id" jsonschema:"Active Face ID window."`
	Version        string `json:"version" jsonschema:"Release version, for example 0.1.173; the commit's server.go must declare it."`
	StoreID        string `json:"store_id" jsonschema:"Protected repository store ID (32 hex); its main must be the built commit."`
	BuildPermit    string `json:"build_permit" jsonschema:"permit_id from release_build_prepare (sealed, successful)."`
	TestPermit     string `json:"test_permit" jsonschema:"Fenced successful module or GitVerse test permit of the same commit."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Required retry key."`
}

type ReleaseApplyOutput struct {
	Version     string `json:"version"`
	Commit      string `json:"commit"`
	Controller  string `json:"controller_sha256"`
	Broker      string `json:"broker_sha256"`
	TestKind    string `json:"test_evidence"`
	OperationID string `json:"operation_id"`
	Unit        string `json:"unit"`
	State       string `json:"state"`
}

type ReleaseApplyStatusInput struct {
	Version string `json:"version" jsonschema:"Version passed to release_apply."`
}

type ReleaseApplyStatusOutput struct {
	Version   string `json:"version"`
	Unit      string `json:"unit"`
	UnitState string `json:"unit_state" jsonschema:"systemd ActiveState/Result of the apply unit; inactive/unknown once collected."`
	Installed string `json:"installed_version"`
	State     string `json:"state" jsonschema:"INSTALLED, APPLYING, FAILED (helper rolled back) or NOT_STARTED."`
}

func releaseApplyUnitName(version string) string {
	return "mcpshka-release-apply-" + strings.ReplaceAll(version, ".", "")
}

func installedVersion(ctx context.Context) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:8765/healthz", nil)
	if err != nil {
		return ""
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var h struct {
		Version string `json:"version"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&h) != nil {
		return ""
	}
	return h.Version
}

func registerReleaseApplyTools(r *toolRegistry) {
	closed, destructive := false, false
	addTool(r, &mcp.Tool{
		Name:        "release_apply",
		Description: "Install a release under the Face ID window without the owner's SSH apply: root checks the sealed local release receipt (build + fenced test of one commit), that the commit is the protected store's main and declares version, re-hashes the root-owned images, stages candidates, helper and plan from that commit, runs coordinated-upgrade --check and starts --apply in its own unit (it restarts MCPshka and rolls both binaries back if health fails). Returns APPLYING; follow with release_apply_status after the restart.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &destructive, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ReleaseApplyInput) (*mcp.CallToolResult, ReleaseApplyOutput, error) {
		owner, err := adminOwner(ctx)
		if err != nil {
			return nil, ReleaseApplyOutput{}, err
		}
		if !releaseApplyVersion.MatchString(in.Version) {
			return nil, ReleaseApplyOutput{}, errors.New("version must look like 0.1.173")
		}
		out, err := runIdempotent(r.store, in.IdempotencyKey, "release_apply", in, func() (ReleaseApplyOutput, error) {
			return runAdminSession[ReleaseApplyOutput](ctx, "release-apply", in.SessionID, owner, in.Version, in.StoreID, in.BuildPermit, in.TestPermit)
		})
		return nil, out, err
	})
	addTool(r, &mcp.Tool{
		Name:        "release_apply_status",
		Description: "State of a release_apply: installed version from /healthz and the apply unit's systemd state. INSTALLED when the running controller reports the version. Read-only.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in ReleaseApplyStatusInput) (*mcp.CallToolResult, ReleaseApplyStatusOutput, error) {
		if !releaseApplyVersion.MatchString(in.Version) {
			return nil, ReleaseApplyStatusOutput{}, errors.New("version must look like 0.1.173")
		}
		out := ReleaseApplyStatusOutput{Version: in.Version, Unit: releaseApplyUnitName(in.Version), Installed: installedVersion(ctx), UnitState: "unknown"}
		show, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if raw, err := exec.CommandContext(show, "/usr/bin/systemctl", "show", "--property=ActiveState,Result", "--value", out.Unit+".service").Output(); err == nil {
			out.UnitState = strings.Join(strings.Fields(string(raw)), "/")
		}
		switch {
		case out.Installed == in.Version:
			out.State = "INSTALLED"
		case strings.HasPrefix(out.UnitState, "active") || strings.HasPrefix(out.UnitState, "activating"):
			out.State = "APPLYING"
		case strings.Contains(out.UnitState, "failed") || strings.HasSuffix(out.UnitState, "/exit-code"):
			out.State = "FAILED"
		default:
			out.State = "NOT_STARTED"
		}
		return nil, out, nil
	})
}
