package rootbroker

import (
	"errors"
	"strings"
	"time"
)

// AgentContinueGrace bounds how long a task admitted in a window may keep
// starting attempts after that window simply expired: the runner unit's own
// limit (RuntimeMaxSec 9 h).
const AgentContinueGrace = 9 * time.Hour

// continueAgentAttempt is the per-attempt check of a running agent task
// (MCP-226: both Codex tasks died UNKNOWN when the window they started in
// ended). An attempt passes when the owner's current window consents (the
// same one, or its renewal with a new id), or when the task's own window only
// expired by time — within the grace and with its consent. A window the
// owner closed or revoked stops new attempts, as before.
func continueAgentAttempt(root string, args []string, now time.Time) error {
	if len(args) != 5 || !validHex(args[1], 32) || !safeOwner(args[2]) || args[2] == "local-stdio" {
		return errors.New("agent-continue requires session, owner, repository and agent set")
	}
	session, owner, path, names := args[1], args[2], args[3], strings.Split(args[4], ",")
	lock, err := openAdminSessionLock(root)
	if err != nil {
		return err
	}
	defer lock.Close()
	current, err := readAdminSession(root, now)
	if err != nil {
		return err
	}
	if current.Owner != owner {
		return errors.New("native_only: no window of the task's owner")
	}
	switch {
	case current.State == "active":
		return requireAgentConsent(root, current, path, names, now)
	case current.State == "expired" && current.ID == session:
		end := adminSessionExpiry(current)
		if now.After(end.Add(AgentContinueGrace)) {
			return errors.New("native_only: the task outlived its window by more than " + AgentContinueGrace.String())
		}
		// The consent as it stood in the window's last second.
		current.State = "active"
		return requireAgentConsent(root, current, path, names, end.Add(-time.Second))
	}
	return errors.New("native_only: the task's window was closed or revoked by the owner")
}
