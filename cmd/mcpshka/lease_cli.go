package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"mcpshka/internal/policy"
	"mcpshka/internal/projectlease"
)

// leaseResetCommand is the owner's «сбрось блокировку <проект>» from a shell
// (R2): it frees a lease only when the holder is proven gone (no owner
// process, job or worktree process) and nothing would be lost (clean
// worktree, HEAD in main). A live holder or unsaved work stays HOLD with the
// reason; the Face ID tools remain the way to decide otherwise.
func leaseResetCommand(args []string) int {
	out := json.NewEncoder(os.Stdout)
	if len(args) != 1 {
		_ = out.Encode(map[string]string{"state": "HOLD", "reason": "usage: mcpshka lease-reset <project path>"})
		return 2
	}
	if os.Geteuid() == 0 {
		// The lease store belongs to the service user; root writes would leave
		// root-owned journal files the service cannot open.
		exe, err := os.Executable()
		if err != nil {
			return 1
		}
		cmd := exec.Command("runuser", "-u", "mcpshka", "--", exe, "lease-reset", args[0])
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				return exit.ExitCode()
			}
			return 1
		}
		return 0
	}
	path, err := filepath.Abs(args[0])
	if err != nil {
		return 2
	}
	result, code := leaseReset(projectlease.New("/var/lib/mcpshka/leases", policy.Default()), path, time.Now(), projectlease.NothingToLose)
	_ = out.Encode(result)
	return code
}

func leaseReset(s *projectlease.Service, path string, now time.Time, lost func(string) string) (map[string]any, int) {
	plan, err := s.PreviewStaleRelease(path, now)
	if err != nil {
		return map[string]any{"state": "HOLD", "project": path, "reason": err.Error(), "next_safe_action": "project_lease_admin_stale_preview (Face ID) if the holder must go anyway"}, 1
	}
	if why := lost(path); why != "" {
		return map[string]any{"state": "HOLD", "project": path, "lease_id": plan.LeaseID, "reason": why, "next_safe_action": "commit or move the work, then repeat"}, 1
	}
	released, err := s.ReleaseStale(plan, now)
	if err != nil {
		return map[string]any{"state": "HOLD", "project": path, "lease_id": plan.LeaseID, "reason": err.Error()}, 1
	}
	return map[string]any{"state": "RELEASED", "project": path, "lease_id": plan.LeaseID, "owner": plan.Owner, "released": released.Released}, 0
}
