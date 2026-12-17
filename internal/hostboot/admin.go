package hostboot

import (
	"context"
	"os"
	"time"

	"mcpshka/internal/failure"
	"mcpshka/internal/transientunit"
)

func Admin[T any](ctx context.Context, args []string, authorize func([]string, time.Time) (*os.File, T, error)) ([]byte, error) {
	if len(args) != 5 || args[3] == "status" {
		return nil, failure.Rejected("INVALID_RECOVERY", "hostboot.admin", "expected a Face ID session, recovery action and allowlisted recipe", nil)
	}
	if err := Validate(args[3], args[4]); err != nil {
		return nil, failure.Rejected("INVALID_RECOVERY", "hostboot.admin", err.Error(), err)
	}
	lock, _, err := authorize(args, time.Now())
	if err != nil {
		if failure.Details(err) != nil {
			return nil, err
		}
		return nil, failure.RejectedAs(failure.ApprovalRequired, "RECOVERY_FACE_ID_REQUIRED", "hostboot.admin", "an active Face ID session for the authenticated owner is required", err)
	}
	defer lock.Close()
	return transientunit.CommandContext(ctx, "/usr/bin/systemd-run",
		"--unit=mcpshka-systemd-recovery", "--quiet", "--wait", "--pipe", "--collect",
		"--property=Type=exec", "--property=RuntimeMaxSec=22s",
		"--property=ProtectSystem=strict", "--property=ProtectHome=yes",
		"--property=ReadWritePaths=/run/systemd/system /etc/systemd/system",
		"--property=NoNewPrivileges=yes", "--property=PrivateTmp=yes",
		"--property=RestrictAddressFamilies=AF_UNIX", "--property=CapabilityBoundingSet=",
		"--", "/usr/local/libexec/mcpshka-broker", "systemd-recovery-worker", args[3], args[4]).Output()
}
