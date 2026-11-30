package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"mcpshka/internal/policy"
	"mcpshka/internal/projectlease"
)

// leaseResetCommand is the owner's «сбрось блокировку <проект>» from a shell
// (R2). Without --force it frees a lease only when the holder is proven gone
// and nothing would be lost. With --force the owner decided: uncommitted work
// goes to branch rescue/<lease>, the lease is revoked, and the old holder's
// next call answers LEASE_REVOKED_BY_OWNER. Root on the box is the owner
// (like memory-optimize); the root broker writes the same store as root.
func leaseResetCommand(args []string) int {
	out := json.NewEncoder(os.Stdout)
	force := len(args) == 2 && args[0] == "--force"
	if force {
		args = args[1:]
	}
	if len(args) != 1 {
		_ = out.Encode(map[string]string{"state": "HOLD", "reason": "usage: mcpshka lease-reset [--force] <project path>"})
		return 2
	}
	if os.Geteuid() != 0 {
		_ = out.Encode(map[string]string{"state": "HOLD", "reason": "run as root on the box (sudo): the owner's shell"})
		return 2
	}
	path, err := filepath.Abs(args[0])
	if err != nil {
		return 2
	}
	s := projectlease.New("/var/lib/mcpshka/leases", policy.Default())
	var result map[string]any
	code := 0
	if force {
		result, code = leaseForce(s, path, "owner-shell", time.Now())
	} else {
		result, code = leaseReset(s, path, time.Now(), projectlease.NothingToLose)
	}
	_ = out.Encode(result)
	return code
}

func leaseReset(s *projectlease.Service, path string, now time.Time, lost func(string) string) (map[string]any, int) {
	plan, err := s.PreviewStaleRelease(path, now)
	if err != nil {
		return map[string]any{"state": "HOLD", "project": path, "reason": err.Error(), "next_safe_action": "mcpshka lease-reset --force " + path + " (the owner decides; work goes to a rescue branch)"}, 1
	}
	if why := lost(path); why != "" {
		return map[string]any{"state": "HOLD", "project": path, "lease_id": plan.LeaseID, "reason": why, "next_safe_action": "mcpshka lease-reset --force " + path + " saves it to rescue/" + plan.LeaseID}, 1
	}
	released, err := s.ReleaseStale(plan, now)
	if err != nil {
		return map[string]any{"state": "HOLD", "project": path, "lease_id": plan.LeaseID, "reason": err.Error()}, 1
	}
	return map[string]any{"state": "RELEASED", "project": path, "lease_id": plan.LeaseID, "owner": plan.Owner, "released": released.Released}, 0
}

func leaseForce(s *projectlease.Service, path, by string, now time.Time) (map[string]any, int) {
	r, err := s.ForceRevoke(path, by, now)
	if err != nil {
		return map[string]any{"state": "HOLD", "project": path, "reason": err.Error()}, 1
	}
	return map[string]any{"state": "REVOKED", "project": path, "lease_id": r.LeaseID, "owner": r.Owner, "rescue_branch": r.RescueBranch, "rescue_commit": r.RescueCommit}, 0
}
