package rootbroker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/selfheal"
	"mcpshka/internal/transientheal"
)

// Automatic reconciliation uses the same abandoned-permit proof and CAS as an
// owner-authorized recovery.
const (
	selfHealStalePermits      = "self-heal-stale-permits"
	selfHealStalePermitsEvery = 10 * time.Minute
	selfHealWorkerBudget      = 25 * time.Second
)

// SelfHealStalePermitsResult is what one automatic pass did.
type SelfHealStalePermitsResult = selfheal.Result

var selfHealGate struct {
	sync.Mutex
	last time.Time
}

// selfHealAdmit spaces automatic passes; the owner's admin reconcile is not
// limited by this.
func selfHealAdmit(now time.Time) error {
	selfHealGate.Lock()
	defer selfHealGate.Unlock()
	if !selfHealGate.last.IsZero() && now.Sub(selfHealGate.last) < selfHealStalePermitsEvery {
		return fmt.Errorf("executor self-heal ran %s ago; nothing changed", now.Sub(selfHealGate.last).Round(time.Second))
	}
	selfHealGate.last = now
	return nil
}

func runExecutorSelfHeal(ctx context.Context, args []string) ([]byte, error) {
	if len(args) != 1 || args[0] != selfHealStalePermits {
		return nil, errors.New("executor-self-heal supports " + selfHealStalePermits + " only")
	}
	if err := selfHealAdmit(time.Now()); err != nil {
		return nil, err
	}
	unit, command, err := legacyLeaseServiceArgs(args)
	if err != nil {
		return nil, err
	}
	if err := validateRootOwnedExecutable("/usr/local/libexec/mcpshka-broker"); err != nil {
		return nil, err
	}
	cmd := brokerCommand(ctx, "/usr/bin/systemd-run", command...)
	out := &limitedBuffer{limit: 65536}
	cmd.Stdout = out
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("executor self-heal worker outcome UNKNOWN; the next pass rechecks every proof (unit %s): %w: %s", unit, err, stderr.Bytes())
	}
	if out.truncated || !json.Valid(out.Bytes()) {
		return nil, errors.New("invalid executor self-heal worker result: UNKNOWN")
	}
	return out.Bytes(), nil
}

// selfHealStalePermitsWorker runs inside the fixed root worker unit.
func selfHealStalePermitsWorker() (SelfHealStalePermitsResult, error) {
	// Whole worker must answer inside the broker deadline (02.12 BROKER_RESPONSE_LOST).
	ctx, cancel := context.WithTimeout(context.Background(), selfHealWorkerBudget)
	defer cancel()
	cfg, _ := LoadConfig("")
	out, err := selfheal.ReconcileLeaseAndPermits(ctx, projectlease.AutoReleaseDefault, executor.PreviewStalePermitsAuthority)
	out.ResetFailed = transientheal.ResetFailed(ctx, cfg.DockerRestart)
	return out, err
}
