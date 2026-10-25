package rootbroker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/failure"
	"mcpshka/internal/heavyqueue"
)

// PID 1 owns each bounded maintenance worker. Broker restart after apply
// schedules an immediate pass; a busy deployment lock postpones deletion.
func RunHostCleanup(ctx context.Context, report func(error)) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		child, cancel := context.WithTimeout(ctx, 5*time.Second)
		args := []string{"--unit=mcpshka-host-cleanup", "--collect", "--no-block", "--quiet",
			"--property=Type=exec", "--property=User=root", "--property=Group=mcpshka", "--property=UMask=0007",
			"--property=RuntimeMaxSec=90s", "--property=MemoryMax=256M", "--property=CPUQuota=25%", "--property=TasksMax=16",
			"--property=Nice=19", "--property=IOSchedulingClass=idle", "--property=PrivateNetwork=yes",
			"--property=NoNewPrivileges=yes", "--property=ProtectSystem=strict", "--property=PrivateTmp=yes",
			"--property=ReadWritePaths=/root /var/lib/mcpshka /var/lib/mcpshka-executor /run/mcpshka-self-deploy.lock",
			executorHelper, "host-cleanup-worker"}
		cmd := exec.CommandContext(child, "/usr/bin/systemd-run", args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
		if out, err := cmd.CombinedOutput(); err != nil && ctx.Err() == nil && report != nil {
			report(fmt.Errorf("host cleanup scheduling: %w: %.512s", err, out))
		}
		cancel()
		timer.Reset(time.Hour)
	}
}
func RunHostCleanupWorker() ([]byte, error) {
	if os.Geteuid() != 0 {
		return nil, executor.Hold(failure.PolicyDenied, "HOST_CLEANUP_ROOT_REQUIRED", "rootbroker.RunHostCleanupWorker", "host cleanup worker requires root", nil)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	// Always sample free space; bounded metadata inventory remains read-only.
	storageErr := executor.UpdateHostStorage(ctx)
	// The idle-priority pass can outrun its budget right after a release; every
	// removal re-plans and is atomic, so the next hourly run simply continues
	// (BUG-20261025-110: a deadline is DEFERRED, not a failed unit).
	deferred := func() ([]byte, error) {
		return json.Marshal(map[string]string{"state": "DEFERRED", "reason": "budget exhausted; the next hourly run continues"})
	}
	if ctx.Err() != nil {
		return deferred()
	}
	if ready, _ := heavyqueue.HostReady(); !ready {
		return json.Marshal(map[string]string{"state": "DEFERRED", "reason": "host load"})
	}
	plan, err := executor.MaintainReleaseStorage(ctx, true)
	raw, _ := json.Marshal(plan)
	if len(raw) <= 1<<20 {
		_ = writeRootFile(executor.AuthorityRoot+"/cleanup-last-plan.json", raw, 0600)
	}
	if ctx.Err() != nil {
		return deferred()
	}
	return raw, errors.Join(storageErr, err)
}
