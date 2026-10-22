package mcpserver

import (
	"context"
	"errors"
	"strings"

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
)

type classifiedError struct {
	class FailureClass
	next  string
	err   error
}

func (e *classifiedError) Error() string {
	return "[" + string(e.class) + "] " + e.err.Error() + " — next_safe_action: " + e.next
}

func (e *classifiedError) Unwrap() error { return e.err }

// failureRules are checked in order: an unknown effect outranks everything,
// because acting on any other class could repeat a mutation.
var failureRules = []struct {
	class FailureClass
	next  string
	marks []string
}{
	{FailFencedUnknown, "the effect may have happened: reconcile with the tool's probe (mutation_contracts) or its *_status/recover tool; never repeat blindly, repeat only with the same idempotency_key", []string{"effect unknown", "outcome unknown", "outcome is unknown", "remains unknown", "launch unknown", "dispatch unknown", "unknown; reconcile", "effect may"}},
	{FailQuotaExhausted, "wait until the reported reset time, or hand the work to the other agent (agent_task)", []string{"usage limit", "session limit", "quota"}},
	{FailAuthRequired, "open a Face ID window: admin_session_prepare → admin_session_begin, the owner confirms, then repeat", []string{"face id", "webauthn", "administrative session", "admin session", "passkey"}},
	{FailApprovalRequired, "request the approval this action names (integration_approve, approval_request) and repeat with its id or token", []string{"approval"}},
	{FailOwnerBusy, "another writer holds it: wait and repeat, work in a sibling worktree, or inspect project_lease_status; never break the lock", []string{"lease", "already active", "locked by", "busy", "in progress elsewhere", "index is locked"}},
	{FailPolicyDenied, "not permitted for this identity or tool: pick an allowed tool with tool_resolve or ask the owner", []string{"lacks scope", "cannot call mutating", "allowlist", "policy", "not permitted", "denied"}},
	{FailTransient, "repeat the same call with the same idempotency_key in ~30 s", []string{"deadline exceeded", "timed out", "timeout", "connection reset", "temporarily", "interrupted", "try again"}},
	{FailDisconnected, "the backend is unreachable: check service_status/health_snapshot, then repeat with the same idempotency_key", []string{"connection refused", "broken pipe", "no such file or directory: /run", "unavailable"}},
	{FailVerified, "nothing changed: fix the stated cause, then repeat (a new idempotency_key only if the arguments change)", []string{"hold", "invalid", "required", "must", "rejected", "mismatch", "unverified"}},
}

func classifyFailure(err error) error {
	if err == nil {
		return nil
	}
	var done *classifiedError
	if errors.As(err, &done) {
		return err
	}
	text := strings.ToLower(err.Error())
	for _, rule := range failureRules {
		for _, mark := range rule.marks {
			if containsMark(text, mark) {
				return &classifiedError{class: rule.class, next: rule.next, err: err}
			}
		}
	}
	return err
}

// classifyHandler wraps a tool handler so every returned error is classified.
func classifyHandler[In, Out any](h func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error)) func(context.Context, *mcp.CallToolRequest, In) (*mcp.CallToolResult, Out, error) {
	return func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		res, out, err := h(ctx, req, in)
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
