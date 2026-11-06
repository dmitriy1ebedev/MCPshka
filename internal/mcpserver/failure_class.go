package mcpserver

import (
	"context"
	"errors"
	"mcpshka/internal/failure"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ROADMAP S1: every tool failure carries a class and one deterministic next
// safe action, so an agent decides from the code instead of guessing from
// prose. The original error stays wrapped (errors.Is/As keep working).

type FailureClass string

const (
	FailFencedUnknown    FailureClass = "FENCED_UNKNOWN"
	FailQuotaExhausted   FailureClass = "QUOTA_EXHAUSTED"
	FailAuthRequired     FailureClass = "AUTH_REQUIRED"
	FailApprovalRequired FailureClass = "APPROVAL_REQUIRED"
	FailOwnerBusy        FailureClass = "OWNER_BUSY"
	FailPolicyDenied     FailureClass = "POLICY_DENIED"
	FailTransient        FailureClass = "TRANSIENT"
	FailDisconnected     FailureClass = "DISCONNECTED"
	FailVerified         FailureClass = "FAILED_VERIFIED"
	FailDeadline         FailureClass = "DEADLINE"
	FailEvidenceMissing  FailureClass = "HOLD_EVIDENCE_MISSING"
)

type classifiedError struct {
	class FailureClass
	next  string
	err   error
}

func (e *classifiedError) Error() string {
	tail := ""
	if e.class == FailPolicyDenied {
		tail = routeForDenial(e.err.Error()).suffix()
	}
	return "[" + string(e.class) + "] " + e.err.Error() + " — disposition=" + failure.Disposition(failure.Class(e.class)) + "; next_safe_action: " + e.next + tail
}

func (e *classifiedError) Unwrap() error { return e.err }

// failureRules are checked in order: an unknown effect outranks everything,
// because acting on any other class could repeat a mutation.
var failureRules = []struct {
	class FailureClass
	marks []string
}{
	{FailFencedUnknown, []string{"effect unknown", "outcome unknown", "outcome is unknown", "remains unknown", "launch unknown", "dispatch unknown", "unknown; reconcile", "effect may"}},
	{FailPolicyDenied, []string{"native_only", "agent_consent"}},
	{FailQuotaExhausted, []string{"usage limit", "session limit", "quota"}},
	{FailAuthRequired, []string{"face id", "webauthn", "administrative session", "admin session", "passkey"}},
	{FailApprovalRequired, []string{"approval"}},
	{FailOwnerBusy, []string{"lease", "already active", "locked by", "busy", "in progress elsewhere", "index is locked"}},
	{FailPolicyDenied, []string{"lacks scope", "cannot call mutating", "allowlist", "policy", "not permitted", "denied"}},
	{FailTransient, []string{"deadline exceeded", "timed out", "timeout", "connection reset", "temporarily", "interrupted", "try again"}},
	{FailDisconnected, []string{"connection refused", "broken pipe", "no such file or directory: /run", "unavailable"}},
	{FailVerified, []string{"invalid", "required", "must", "rejected", "mismatch"}},
}

func classifyFailure(err error) error {
	if err == nil {
		return nil
	}
	var done *classifiedError
	if errors.As(err, &done) {
		return err
	}

	if failure.Details(err) != nil {
		return err
	}
	if errors.Is(err, failure.ErrHold) || err.Error() == failure.ErrHold.Error() {
		return failure.NewHold(failure.FencedUnknown, "HOLD_REASON_MISSING", "mcpserver.classifyFailure", "legacy HOLD without diagnostic evidence; inspect operation before retry", err)
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return failure.Context(context.Background(), "mcpserver.classifyFailure", 0, err)
	}
	text := strings.ToLower(err.Error())
	if strings.Contains(text, "lease receipt") || strings.Contains(text, "resume receipt is stale") {
		e := failure.NewHold(failure.EvidenceMissing, "STALE_LEASE_RECEIPT", "lease.reconcile", "cached ownership is no longer current; inspect holder before acquiring again", err)
		e.NextSafeAction = failure.Action{Tool: "tool_resolve", Arguments: map[string]any{"goal": "project_context"}}
		return e
	}
	// The caller's own lease went silent: its next step is a heartbeat with
	// the token it holds, not waiting for "another owner".
	if strings.Contains(text, "lease heartbeat is stale") {
		return &classifiedError{class: FailOwnerBusy, next: failure.Action{Tool: "project_lease_heartbeat", Arguments: map[string]any{}}.String(), err: err}
	}
	for _, rule := range failureRules {
		for _, mark := range rule.marks {
			if containsMark(text, mark) {
				return &classifiedError{class: rule.class, next: failure.DefaultAction(failure.Class(rule.class)).String(), err: err}
			}
		}
	}

	if containsMark(text, "hold") || containsMark(text, "unverified") {
		return failure.NewHold(failure.FencedUnknown, "HOLD_REASON_UNCLASSIFIED", "mcpserver.classifyFailure", "HOLD evidence has no typed reason; inspect operation before retry", err)
	}
	return err
}

// classifyHandler wraps a tool handler so every returned error is classified.
func classifyHandler[In, Out any](h func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error)) func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {

		started := time.Now()
		res, out, err := h(ctx, req, in)
		if err != nil && failure.Details(err) == nil && (ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
			var budget time.Duration
			if deadline, ok := ctx.Deadline(); ok {
				budget = max(time.Duration(0), deadline.Sub(started))
			}
			err = failure.Context(ctx, "mcpserver.classifyHandler", budget, err)
		}
		return res, out, classifyFailure(err)
	}
}

// containsMark finds mark as a whole word or phrase: "release" must not read
// as "lease" (an invalid release request was classified OWNER_BUSY,
// BUG-20261023-64).
func containsMark(text, mark string) bool {
	for from := 0; ; {
		i := strings.Index(text[from:], mark)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(mark)
		if (i == 0 || !wordByte(text[i-1])) && (end == len(text) || !wordByte(text[end])) {
			return true
		}
		from = i + 1
	}
}

func wordByte(b byte) bool {
	return b == '_' || b >= 'a' && b <= 'z' || b >= '0' && b <= '9'
}
