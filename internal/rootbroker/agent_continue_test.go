package rootbroker

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"mcpshka/internal/rootstate"
)

// MCP-226: a task admitted in a window keeps starting attempts after the
// window expired by time; the owner's close still stops it.
func TestAgentContinueOutlivesExpiryNotClose(t *testing.T) {
	root, now := adminTestRoot(t), time.Now().UTC()
	grant := testAdminSession(now.Add(-2 * time.Minute))
	if err := saveAdminSession(root, grant, now); err != nil {
		t.Fatal(err)
	}
	challenge := passkeySession{ID: grant.ID, Owner: grant.Owner, Scope: adminSessionScope,
		Policy: AdminSessionPolicy, PlanVersion: adminSessionPlanVersion, Generation: grant.Generation - 1,
		CreatedAt: now.Add(-3 * time.Minute), ExpiresAt: now.Add(-time.Minute),
		Data: webauthn.SessionData{UserVerification: protocol.VerificationRequired}}
	raw, _ := json.Marshal(challenge)
	var record map[string]any
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}
	record["agent_consent"] = map[string]any{"path": "/root/repos/mcpshka", "agents": []string{"codex"}}
	if err := rootstate.WriteJSON(filepath.Join(root, "passkey-"+grant.ID+".json"), record, true); err != nil {
		t.Fatal(err)
	}
	args := func(agent string) []string {
		return []string{"agent-continue", grant.ID, grant.Owner, "/root/repos/mcpshka", agent}
	}
	end := adminSessionExpiry(grant)
	for _, tc := range []struct {
		name  string
		agent string
		at    time.Time
		ok    bool
	}{
		{"active window", "codex", now, true},
		{"unapproved agent", "claude", now, false},
		{"window expired by time", "codex", end.Add(time.Hour), true},
		{"beyond the runner limit", "codex", end.Add(AgentContinueGrace + time.Minute), false},
	} {
		if err := continueAgentAttempt(root, args(tc.agent), tc.at); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	other := args("codex")
	other[2] = "someone-else"
	if err := continueAgentAttempt(root, other, now); err == nil {
		t.Error("foreign owner continued")
	}
	grant.State = "closed"
	if err := saveAdminSession(root, grant, now); err != nil {
		t.Fatal(err)
	}
	if err := continueAgentAttempt(root, args("codex"), now); err == nil || !strings.Contains(err.Error(), "closed or revoked") {
		t.Errorf("closed window continued: %v", err)
	}
}
