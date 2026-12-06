package systemdrecovery

import (
	"context"
	"encoding/json"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/authn"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/failure"
	"mcpshka/internal/hostboot"
	"mcpshka/internal/tooldef"
)

type statusInput struct {
	Recipe string `json:"recipe" jsonschema:"Allowlisted recipe lane-native-host-route-go-disable."`
}

type changeInput struct {
	Recipe         string `json:"recipe" jsonschema:"Allowlisted recipe lane-native-host-route-go-disable."`
	Action         string `json:"action" jsonschema:"apply, persist, or rollback."`
	AdminSessionID string `json:"admin_session_id" jsonschema:"Active Face ID admin session for the authenticated owner."`
	IdempotencyKey string `json:"idempotency_key" jsonschema:"Stable retry key for this action."`
}

func Register(add func(tooldef.Def)) {
	add(tooldef.New(&mcp.Tool{
		Name: "systemd_recovery_status", Description: "Inspect the allowlisted systemd recovery drop-in and service result.",
		OutputSchema: map[string]any{"type": "object"}, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in statusInput) (*mcp.CallToolResult, json.RawMessage, error) {
		if err := hostboot.Validate("status", in.Recipe); err != nil {
			return nil, nil, failure.Rejected("INVALID_RECOVERY", "systemdrecovery.status", err.Error(), err)
		}
		ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()
		out, err := brokerclient.Run(ctx, "host-boot", "recovery-status", in.Recipe)
		return nil, json.RawMessage(out), err
	}))
	add(tooldef.New(&mcp.Tool{
		Name: "systemd_recovery", Description: "Use Face ID to apply and verify a fixed runtime systemd recovery recipe, persist a verified drop-in, or roll it back.",
		OutputSchema: map[string]any{"type": "object"},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in changeInput) (*mcp.CallToolResult, json.RawMessage, error) {
		if err := hostboot.Validate(in.Action, in.Recipe); err != nil || in.Action == "status" {
			return nil, nil, failure.Rejected("INVALID_RECOVERY", "systemdrecovery.change", "use an allowlisted recipe with apply, persist or rollback", err)
		}
		ctx = tooldef.InvocationContext(ctx, req)
		identity, ok := authn.IdentityFromContext(ctx)
		if !ok || identity.ID == "" || identity.ID == "local-stdio" || in.AdminSessionID == "" {
			return nil, nil, failure.Rejected("RECOVERY_FACE_ID_REQUIRED", "systemdrecovery.change", "authenticated owner and active Face ID session required", nil)
		}
		ctx, cancel := context.WithTimeout(ctx, 32*time.Second)
		defer cancel()
		out, err := brokerclient.Run(ctx, "admin-session", "systemd-recovery", in.AdminSessionID, authn.ClientOwner(ctx), in.Action, in.Recipe)
		if detail := failure.Details(err); detail != nil && detail.Hold && !detail.NoEffect {
			detail.NextSafeAction = failure.Action{Tool: "admin", Arguments: map[string]any{"action": "systemd_recovery_status", "recipe": in.Recipe}}
		}
		return nil, json.RawMessage(out), err
	}))
}
