package mcpserver

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/filesystem"
)

const haStagingFile = "/var/lib/chatops/ha-bridge/automations.yaml"

// The authenticated broker's JSON envelope is capped at 16 KiB. A 10 KiB
// YAML staging file fits after base64 encoding and argument metadata.
const maxRootTaskPayload = 10240

type RootTaskInput struct {
	TaskID string `json:"task_id" jsonschema:"32-character task identifier returned by root_task_prepare."`
}
type RootTaskAuthorizeInput struct {
	TaskID         string `json:"task_id"`
	Scope          string `json:"scope"`
	LiveSHA        string `json:"live_sha"`
	StagedSHA      string `json:"staged_sha"`
	Code           string `json:"code" jsonschema:"One 6-digit Apple Passwords TOTP code, never a root password or recovery secret."`
	IdempotencyKey string `json:"idempotency_key"`
}
type RootTaskPasskeyInput struct {
	TaskID         string `json:"task_id"`
	LiveSHA        string `json:"live_sha"`
	StagedSHA      string `json:"staged_sha"`
	IdempotencyKey string `json:"idempotency_key"`
}
type RootTaskPasskeyResult struct {
	TaskID    string `json:"task_id"`
	Scope     string `json:"scope"`
	State     string `json:"state"`
	URL       string `json:"url"`
	ExpiresAt string `json:"expires_at"`
	LiveSHA   string `json:"live_sha"`
	StagedSHA string `json:"staged_sha"`
}
type RootTaskExecuteInput struct {
	TaskID         string `json:"task_id"`
	Action         string `json:"action" jsonschema:"apply or close the approved task; no arbitrary shell commands."`
	IdempotencyKey string `json:"idempotency_key"`
}
type RootTaskResult struct {
	TaskID         string `json:"task_id,omitempty"`
	Scope          string `json:"scope"`
	State          string `json:"state"`
	LiveSHA        string `json:"live_sha,omitempty"`
	StagedSHA      string `json:"staged_sha,omitempty"`
	ExpiresAt      string `json:"expires_at,omitempty"`
	BackupCreated  bool   `json:"backup_created,omitempty"`
	ReloadRequired bool   `json:"reload_required,omitempty"`
	Instructions   string `json:"instructions,omitempty"`
}

func decodeRootTask(ctx context.Context, args ...string) (RootTaskResult, error) {
	raw, e := brokerclient.Run(ctx, "root-task", args...)
	if e != nil {
		return RootTaskResult{}, e
	}
	var out RootTaskResult
	if e = json.Unmarshal(raw, &out); e != nil {
		return RootTaskResult{}, errors.New("invalid privileged broker response")
	}
	return out, nil
}
func newTaskID() (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return hex.EncodeToString(b), nil
}
func getStagedAutomations(files *filesystem.Service) ([]byte, string, error) {
	doc, e := files.Read(haStagingFile, 0, maxRootTaskPayload, false)
	if e != nil {
		return nil, "", e
	}
	if doc.Encoding != "utf-8" || doc.Truncated || doc.TotalBytes <= 0 || doc.TotalBytes > maxRootTaskPayload {
		return nil, "", errors.New("staged HA YAML must be UTF-8 and under 46KB")
	}
	b := []byte(doc.Text)
	h := sha256.Sum256(b)
	return b, hex.EncodeToString(h[:]), nil
}
func registerRootTaskTools(r *toolRegistry, files *filesystem.Service) {
	closed := false
	addTool(r, &mcp.Tool{Name: "root_task_prepare", Description: "Prepare a task-scoped privileged Home Assistant automation update. Reports the exact current/staged SHA-256 and task ID before asking for one Apple Passwords code. No elevation, code, or root password needed for preview.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in struct{}) (*mcp.CallToolResult, RootTaskResult, error) {
		var out RootTaskResult
		_, stage, e := getStagedAutomations(files)
		if e != nil {
			return nil, out, e
		}
		out, e = decodeRootTask(ctx, "inspect")
		if e != nil {
			return nil, out, e
		}
		id, e := newTaskID()
		if e != nil {
			return nil, RootTaskResult{}, e
		}
		out.TaskID = id
		out.StagedSHA = stage
		out.Instructions = "Review task scope and hashes, then supply one current six-digit TOTP code from Apple Passwords. Do not provide the TOTP enrollment secret."
		return nil, out, nil
	})
	addTool(r, &mcp.Tool{Name: "root_task_status", Description: "Read the current task-scoped root authorization state, expiration and pinned content hashes, without disclosing secrets.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in RootTaskInput) (*mcp.CallToolResult, RootTaskResult, error) {
		out, e := decodeRootTask(ctx, "status", in.TaskID, uploadOwner(ctx))
		return nil, out, e
	})
	addTool(r, &mcp.Tool{Name: "root_task_begin_passkey", Description: "Prepare a five-minute, SHA-pinned WebAuthn Face ID confirmation link. No TOTP, root password or full-root shell. Requires an enrolled passkey and configured HTTPS origin.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in RootTaskPasskeyInput) (*mcp.CallToolResult, RootTaskPasskeyResult, error) {
		var out RootTaskPasskeyResult
		_, staged, e := getStagedAutomations(files)
		if e != nil {
			return nil, out, e
		}
		if staged != in.StagedSHA {
			return nil, out, errors.New("staged SHA changed since preview")
		}
		raw, e := brokerclient.Run(ctx, "passkey", "begin", in.TaskID, uploadOwner(ctx), in.LiveSHA, in.StagedSHA)
		if e != nil {
			return nil, out, e
		}
		var prepared struct {
			TaskID    string `json:"task_id"`
			State     string `json:"state"`
			Origin    string `json:"origin"`
			Scope     string `json:"scope"`
			LiveSHA   string `json:"live_sha"`
			StagedSHA string `json:"staged_sha"`
			ExpiresAt string `json:"expires_at"`
		}
		if e = json.Unmarshal(raw, &prepared); e != nil {
			return nil, out, e
		}
		if prepared.State != "pending" || prepared.TaskID != in.TaskID {
			return nil, out, errors.New("untrusted broker preparation")
		}
		out = RootTaskPasskeyResult{TaskID: prepared.TaskID, Scope: prepared.Scope, State: prepared.State, URL: prepared.Origin + "/approval/" + in.TaskID, LiveSHA: prepared.LiveSHA, StagedSHA: prepared.StagedSHA, ExpiresAt: prepared.ExpiresAt}
		return nil, out, nil
	})
	addTool(r, &mcp.Tool{Name: "root_task_authorize", Description: "Authorize one entire approved HA automation task with a single fresh Apple Passwords TOTP code. The code is consumed by the privileged broker, never stored in MCPshka receipts; all subsequent allowed task steps use task_id without repeating a code. Does NOT unlock an unrestricted root shell.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in RootTaskAuthorizeInput) (*mcp.CallToolResult, RootTaskResult, error) {
		if len(in.Code) != 6 {
			return nil, RootTaskResult{}, errors.New("six digit TOTP code required")
		}
		if in.Scope != "homeassistant_automations" {
			return nil, RootTaskResult{}, errors.New("unsupported task scope")
		}
		_, stage, e := getStagedAutomations(files)
		if e != nil {
			return nil, RootTaskResult{}, e
		}
		if stage != in.StagedSHA {
			return nil, RootTaskResult{}, errors.New("staged SHA changed since preview")
		}
		out, e := decodeRootTask(ctx, "authorize", in.TaskID, in.Scope, in.LiveSHA, in.StagedSHA, uploadOwner(ctx), in.Code)
		return nil, out, e
	})
	addTool(r, &mcp.Tool{Name: "root_task_execute", Description: "Perform a fixed allowlisted step of a previously TOTP-approved root task (HA automations: apply or close). Never asks for another OTP while task authorization is active. SHA-guarded apply makes a root-owned backup. Does not permit arbitrary commands.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in RootTaskExecuteInput) (*mcp.CallToolResult, RootTaskResult, error) {
		if in.Action != "apply" && in.Action != "rollback" && in.Action != "close" {
			return nil, RootTaskResult{}, errors.New("unsupported task action")
		}
		argv := []string{"execute", in.Action, in.TaskID, uploadOwner(ctx)}
		if in.Action == "apply" {
			content, _, e := getStagedAutomations(files)
			if e != nil {
				return nil, RootTaskResult{}, e
			}
			encoded := base64.StdEncoding.EncodeToString(content)
			if len(encoded) > 65536 {
				return nil, RootTaskResult{}, errors.New("too many automation bytes for broker request")
			}
			for len(encoded) > 0 {
				n := len(encoded)
				if n > 2800 {
					n = 2800
				}
				argv = append(argv, encoded[:n])
				encoded = encoded[n:]
			}
		}
		out, e := decodeRootTask(ctx, argv...)
		return nil, out, e
	})
}
