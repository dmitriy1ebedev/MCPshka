package mcpserver

import (
	"errors"
	"strings"
	"testing"
)

func TestClassifyFailureUsesTodaysRealMessages(t *testing.T) {
	for _, tc := range []struct {
		msg  string
		want FailureClass
	}{
		{"fast-forward outcome UNKNOWN; inspect checkout before retry", FailFencedUnknown},
		{"after probe failed; effect UNKNOWN: state", FailFencedUnknown},
		{"codex usage limit reached until 15:32", FailQuotaExhausted},
		{"Face ID administration revoked or superseded: HOLD", FailAuthRequired},
		{"integration is not released by root: HOLD; approval missing", FailApprovalRequired},
		{"interactive holder identity requires reconciliation: HOLD; lease", FailOwnerBusy},
		{"checkout index is locked by another Git operation (12s old): HOLD", FailOwnerBusy},
		{`identity "reader" lacks scope for tool "exec_start"`, FailPolicyDenied},
		{"state operation interrupted: context deadline exceeded", FailTransient},
		{"read unix @->/run/mcpshka-broker/broker.sock: read: connection reset by peer", FailTransient},
		{"dial unix /run/mcpshka-broker/broker.sock: connect: connection refused", FailDisconnected},
		{"executor HOLD: disk reserve: need 9 GB free, have 8 GB", FailVerified},
		{`unknown tool "x"; find it with tool_resolve`, ""},
	} {
		err := classifyFailure(errors.New(tc.msg))
		var c *classifiedError
		got := FailureClass("")
		if errors.As(err, &c) {
			got = c.class
		}
		if got != tc.want {
			t.Fatalf("%q: want %q, got %q", tc.msg, tc.want, got)
		}
		if got != "" && (!strings.HasPrefix(err.Error(), "["+string(got)+"] ") || !strings.Contains(err.Error(), "next_safe_action: ")) {
			t.Fatalf("%q: class or action missing from %q", tc.msg, err)
		}
	}
}

func TestClassifyFailureKeepsCauseAndDoesNotRelabel(t *testing.T) {
	base := errors.New("effect UNKNOWN")
	once := classifyFailure(base)
	if !errors.Is(once, base) {
		t.Fatal("errors.Is lost the cause")
	}
	if twice := classifyFailure(once); twice != once {
		t.Fatal("a classified error was wrapped again")
	}
	if classifyFailure(nil) != nil {
		t.Fatal("nil became an error")
	}
}

func TestFailureMarksMatchWholeWords(t *testing.T) {
	for text, want := range map[string]FailureClass{
		"invalid release build preparation":           FailVerified,
		"project lease is held by another writer":     FailOwnerBusy,
		"lease recovery preview-stale-lease refused":  FailOwnerBusy,
		"the release gate is unavailable":             FailDisconnected,
		"approval token required for release_prepare": FailApprovalRequired,
	} {
		var c *classifiedError
		if !errors.As(classifyFailure(errors.New(text)), &c) || c.class != want {
			t.Fatalf("%q: got %v, want %s", text, c, want)
		}
	}
}
