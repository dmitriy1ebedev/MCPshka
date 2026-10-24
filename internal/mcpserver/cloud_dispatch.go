package mcpserver

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/cloudtasks"
	"mcpshka/internal/rootbroker"
	"mcpshka/internal/statestore"
)

type CloudDispatchInput struct {
	SessionID      string `json:"admin_session_id"`
	Provider       string `json:"provider" jsonschema:"codex_cloud or claude_cloud; unsupported routes return a durable blocked receipt."`
	Commit         string `json:"commit" jsonschema:"Full immutable MCPshka source commit; working tree changes are excluded."`
	Prompt         string `json:"prompt"`
	Acceptance     string `json:"acceptance"`
	IdempotencyKey string `json:"idempotency_key"`
}
type CloudPollInput struct {
	SessionID      string `json:"admin_session_id"`
	ID             string `json:"id"`
	IdempotencyKey string `json:"idempotency_key"`
}

type cloudDispatchBroker func(context.Context, string, string, string, string) (cloudtasks.DispatchReceipt, error)

func callCloudBroker(ctx context.Context, action, session, owner, raw string) (cloudtasks.DispatchReceipt, error) {
	return runAdminSession[cloudtasks.DispatchReceipt](ctx, action, session, owner, raw)
}

func requireCloudSession(ctx context.Context, session, owner string) error {
	if session == "" {
		return errors.New("active Face ID administrative session required")
	}
	v, err := runAdminSession[rootbroker.AdminSessionView](ctx, "status", session, owner)
	if err != nil {
		return err
	}
	if v.ID != session || v.Owner != owner || v.State != "active" || v.AuthMethod != "webauthn" {
		return errors.New("active owner-bound Face ID administrative session required")
	}
	return nil
}

func dispatchCloud(ctx context.Context, j *cloudtasks.Journal, in CloudDispatchInput, owner string, call cloudDispatchBroker) (cloudtasks.DispatchReceipt, error) {
	if in.IdempotencyKey == "" || len(in.IdempotencyKey) > 128 {
		return cloudtasks.DispatchReceipt{}, errors.New("bounded idempotency_key required")
	}
	p := cloudtasks.DispatchRequest{ID: cloudtasks.DispatchID(owner, in.IdempotencyKey), Owner: owner, Provider: in.Provider, Commit: in.Commit, Prompt: in.Prompt, Acceptance: in.Acceptance}
	old, won, err := j.Claim(p)
	if err != nil || !won {
		return old, err
	}
	raw, _ := json.Marshal(p)
	next, err := call(ctx, "cloud-agent-start", in.SessionID, owner, string(raw))
	if err != nil {
		return old, nil
	} // UNKNOWN must be reconciled, never resubmitted.
	return j.Finish(old, next)
}

func registerCloudDispatch(r *toolRegistry, db *statestore.DB) {
	closed := false
	addTool(r, &mcp.Tool{Name: "cloud_agent_task", Description: "Start one cloud coding task on an immutable MCPshka snapshot under Face ID. Durable SQLite receipt; identical retries never resubmit UNKNOWN. No local agent, apply, main write or deployment. Poll cloud_agent_poll; publish/review the resulting PR, then GitVerse CI and integration_ship.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in CloudDispatchInput) (*mcp.CallToolResult, cloudtasks.DispatchReceipt, error) {
			owner, err := adminOwner(ctx)
			if err != nil {
				return nil, cloudtasks.DispatchReceipt{}, err
			}
			if err = requireCloudSession(ctx, in.SessionID, owner); err != nil {
				return nil, cloudtasks.DispatchReceipt{}, err
			}
			j, err := cloudtasks.New(db)
			if err != nil {
				return nil, cloudtasks.DispatchReceipt{}, err
			}
			out, err := dispatchCloud(ctx, j, in, owner, callCloudBroker)
			return nil, out, err
		})
	addTool(r, &mcp.Tool{Name: "cloud_agent_poll", Description: "Query the authenticated provider once and update its durable SQLite receipt under Face ID. No task submission or local apply. A completed task without a same-repository result branch/PR remains awaiting_pr; even a result requires GitVerse CI and integration_ship.", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: false, OpenWorldHint: &closed}},
		func(ctx context.Context, _ *mcp.CallToolRequest, in CloudPollInput) (*mcp.CallToolResult, cloudtasks.DispatchReceipt, error) {
			owner, err := adminOwner(ctx)
			if err != nil {
				return nil, cloudtasks.DispatchReceipt{}, err
			}
			if err = requireCloudSession(ctx, in.SessionID, owner); err != nil {
				return nil, cloudtasks.DispatchReceipt{}, err
			}
			j, err := cloudtasks.New(db)
			if err != nil {
				return nil, cloudtasks.DispatchReceipt{}, err
			}
			old, err := j.Dispatch(in.ID)
			if err != nil {
				return nil, old, err
			}
			if old.Owner != owner {
				return nil, cloudtasks.DispatchReceipt{}, errors.New("cloud task belongs to another owner")
			}
			if old.ProviderTaskID == "" || old.State == "result" || old.State == "failed" {
				return nil, old, nil
			}
			raw, _ := json.Marshal(old)
			next, err := callCloudBroker(ctx, "cloud-agent-poll", in.SessionID, owner, string(raw))
			if err != nil {
				return nil, old, err
			}
			out, err := j.Finish(old, next)
			return nil, out, err
		})
}
