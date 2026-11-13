package mcpserver

import (
	"time"

	"mcpshka/internal/agents"
)

// leaseHeldBy: an unreadable lease counts as held, so doubt never frees it.
func (r *toolRegistry) leaseHeldBy(path, owner string) bool {
	st, err := r.leases.Status(path)
	return err != nil || (st.Held && st.Owner == owner)
}

// releaseTaskLease frees the lease a cancelled task left behind through the
// same proof as project_lease_admin_stale_release (its agent_task ended, no
// jobs), so a cancel is one call, not three.
func (r *toolRegistry) releaseTaskLease(t agents.Task) string {
	if t.State != "cancelled" || !r.leaseHeldBy(t.Path, "agent-task:"+t.ID) {
		return "not held"
	}
	plan, err := r.leases.PreviewStaleRelease(t.Path, time.Now())
	if err == nil {
		_, err = r.leases.ReleaseStale(plan, time.Now())
	}
	if err != nil {
		return "kept: " + err.Error()
	}
	return "released"
}
