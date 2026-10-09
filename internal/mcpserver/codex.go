package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/idempotency"
)

type CodexSessionsInput struct {
	Cursor   string `json:"cursor,omitempty"`
	Limit    int    `json:"limit,omitempty"`
	CWD      string `json:"cwd,omitempty"`
	Archived bool   `json:"archived,omitempty"`
}
type CodexSessionInput struct {
	SessionID        string `json:"session_id"`
	Cursor           string `json:"cursor,omitempty"`
	Limit            int    `json:"limit,omitempty"`
	OutputLimitBytes int    `json:"output_limit_bytes,omitempty"`
}
type CodexTaskInput struct {
	SessionID      string `json:"session_id"`
	Message        string `json:"message"`
	Mode           string `json:"mode,omitempty" jsonschema:"queue (default) for existing session owner, or start a read-only turn in an already loaded idle session."`
	IdempotencyKey string `json:"idempotency_key"`
}
type CodexTaskProbeInput struct {
	SessionID string `json:"session_id"`
	QueueID   string `json:"queue_id,omitempty"`
}

// CodexCapacityStatus reports only observable session state. Account-wide quota
// is intentionally omitted: the bridge has no authenticated quota source.
type CodexCapacityStatus struct {
	Source          string  `json:"source"`
	ObservedAt      string  `json:"observed_at"`
	SessionID       string  `json:"session_id"`
	TurnState       string  `json:"turn_state"`
	QuotaRemaining  *int64  `json:"quota_remaining"`
	ResetAt         *string `json:"reset_at"`
	Confidence      string  `json:"confidence"`
	HandoffRequired bool    `json:"handoff_required"`
}

type codexUnknownError struct{ error }

func (codexUnknownError) UnknownOutcome() bool { return true }

var codexRPC = func(ctx context.Context, operation string, input any) (map[string]any, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	child, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	output, err := brokerclient.Run(child, "codex", operation, string(raw))
	if err != nil {
		return nil, err
	}
	var result map[string]any
	if len(output) > 48000 {
		return nil, errors.New("Codex output budget exceeded")
	}
	if err := json.Unmarshal(output, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func registerCodexTools(registry *toolRegistry, store *idempotency.Store) {
	closed := false
	nonDestructive := false
	addTool(registry, &mcp.Tool{Name: "codex_sessions_list", Description: "Find local Codex sessions through the existing daemon; bounded pagination. Cloud-only history is not verified. Capability codex.sessions_list.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in CodexSessionsInput) (*mcp.CallToolResult, map[string]any, error) {
		if in.Limit == 0 {
			in.Limit = 10
		}
		if in.Limit < 1 || in.Limit > 30 {
			return nil, nil, errors.New("limit must be 1..30")
		}
		out, err := codexRPC(ctx, "sessions_list", in)
		return nil, out, err
	})
	addTool(registry, &mcp.Tool{Name: "codex_session_read", Description: "Read a bounded page of original local Codex messages and command outcomes, with redaction and UNTRUSTED provenance. Never resumes a session. Capability codex.session_read.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in CodexSessionInput) (*mcp.CallToolResult, map[string]any, error) {
		if in.Limit == 0 {
			in.Limit = 3
		}
		if in.OutputLimitBytes == 0 {
			in.OutputLimitBytes = 16000
		}
		out, err := codexRPC(ctx, "session_read", in)
		return nil, out, err
	})
	addTool(registry, &mcp.Tool{Name: "codex_task_submit", Description: "Send one idempotent user task to an existing loaded Codex session. Default queues it for the owner; start requires idle and forces read-only sandbox. Never creates/resumes another coding worker. Probe with codex_task_status and read results with codex_session_read. Capability codex.task_submit.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in CodexTaskInput) (*mcp.CallToolResult, map[string]any, error) {
		if strings.TrimSpace(in.IdempotencyKey) == "" || len(in.Message) > 4096 {
			return nil, nil, errors.New("retry key and message up to 4096 bytes required")
		}
		if in.Mode == "" {
			in.Mode = "queue"
		}
		if in.Mode != "queue" && in.Mode != "start" {
			return nil, nil, errors.New("mode must be queue or start")
		}
		sum := sha256.Sum256([]byte(in.IdempotencyKey))
		requestID := hex.EncodeToString(sum[:16])
		payload := map[string]any{"session_id": in.SessionID, "message": in.Message, "request_id": requestID, "mode": in.Mode}
		out, err := runIdempotent(store, in.IdempotencyKey, "codex_task_submit", payload, func() (map[string]any, error) {
			out, err := codexRPC(ctx, "task_submit", payload)
			if err != nil {
				return nil, codexUnknownError{err}
			}
			return out, nil
		})
		return nil, out, err
	})
	addTool(registry, &mcp.Tool{Name: "codex_capacity_status", Description: "Read-only Codex session capacity evidence. Account quota is unknown unless a verified quota API exists; never infer it from turn usage. No takeover or lease mutation.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in CodexTaskProbeInput) (*mcp.CallToolResult, CodexCapacityStatus, error) {
		if strings.TrimSpace(in.SessionID) == "" {
			return nil, CodexCapacityStatus{}, errors.New("session_id required")
		}
		out, err := codexRPC(ctx, "task_status", in)
		if err != nil {
			return nil, CodexCapacityStatus{}, err
		}
		state := codexCapacityState(out, in.SessionID)
		return nil, CodexCapacityStatus{Source: "codex_task_status", ObservedAt: time.Now().UTC().Format(time.RFC3339), SessionID: in.SessionID, TurnState: state, QuotaRemaining: nil, ResetAt: nil, Confidence: "session-only; account-quota-unknown", HandoffRequired: false}, nil
	})
	addTool(registry, &mcp.Tool{Name: "codex_task_status", Description: "Probe existing session and queue without starting a turn; read final result through codex_session_read.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in CodexTaskProbeInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := codexRPC(ctx, "task_status", in)
		return nil, out, err
	})
	addTool(registry, &mcp.Tool{Name: "codex_task_cancel", Description: "Compensate a queued submission by its natural session/queue key. Cannot interrupt the owner's active turn or undo already completed work.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, DestructiveHint: &nonDestructive, OpenWorldHint: &closed}}, func(ctx context.Context, req *mcp.CallToolRequest, in CodexTaskProbeInput) (*mcp.CallToolResult, map[string]any, error) {
		out, err := codexRPC(ctx, "task_cancel", in)
		return nil, out, err
	})
}

func codexCapacityState(out map[string]any, sessionID string) string {
	if raw, present := out["session"]; present {
		session, ok := raw.(map[string]any)
		if !ok || session["session_id"] != sessionID {
			return "unknown"
		}
		status, ok := session["status"].(map[string]any)
		if !ok {
			return "unknown"
		}
		state, _ := status["type"].(string)
		switch state {
		case "active", "idle", "notLoaded", "systemError":
			return state
		}
		return "unknown"
	}
	if state, ok := out["state"].(string); ok {
		switch state {
		case "running", "queued", "idle", "completed", "failed", "cancelled", "blocked":
			return state
		}
	}
	return "unknown"
}
