package executor

import (
	"context"
	"errors"
	"strings"
	"time"
)

type integrationMaintenanceBackend interface {
	Status(context.Context, string) (IntegrationRuntime, error)
	Fence(context.Context, string) (IntegrationRuntime, error)
	RecoverFence(context.Context, string) (IntegrationRuntime, error)
	Recover(context.Context, string) (IntegrationClaim, error)
	Abort(context.Context, string) (IntegrationClaim, error)
	Retire(context.Context, string) error
}
type liveIntegrationMaintenance struct{}

func (liveIntegrationMaintenance) Status(ctx context.Context, id string) (IntegrationRuntime, error) {
	return IntegrationRuntimeStatus(ctx, id)
}
func (liveIntegrationMaintenance) Fence(ctx context.Context, id string) (IntegrationRuntime, error) {
	return FenceIntegrationWorker(ctx, id)
}
func (liveIntegrationMaintenance) RecoverFence(ctx context.Context, id string) (IntegrationRuntime, error) {
	return RecoverIntegrationWorker(ctx, id)
}
func (liveIntegrationMaintenance) Recover(ctx context.Context, id string) (IntegrationClaim, error) {
	return RecoverIntegration(ctx, id)
}
func (liveIntegrationMaintenance) Abort(ctx context.Context, id string) (IntegrationClaim, error) {
	return AbortProtectedIntegration(ctx, id)
}
func (liveIntegrationMaintenance) Retire(ctx context.Context, id string) error {
	_, err := RetireOwnedGitBranch(ctx, id)
	return err
}

// Only already-dispatched, root-sealed integrations are continued. Neither
// untrusted queue rows nor elapsed time authorize launching or signalling.
func MaintainIntegrationWorkers(ctx context.Context, after string) (string, error) {
	if err := ctx.Err(); err != nil {
		return after, err
	}
	c, err := OpenAuthority()
	if err != nil {
		return after, err
	}
	keys, err := c.db.ListPage(ctx, "executor/integration-launches/", after, 4)
	if err != nil {
		return after, err
	}
	if len(keys) == 0 && after != "" {
		keys, err = c.db.ListPage(ctx, "executor/integration-launches/", "", 4)
		if err != nil {
			return after, err
		}
	}
	if len(keys) == 0 {
		return "", nil
	}
	var failed error
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return after, err
		}
		after = key
		permit := strings.TrimSuffix(strings.TrimPrefix(key, "executor/integration-launches/"), ".json")
		if !idPattern.MatchString(permit) {
			failed = ErrHold
			continue
		}
		m, err := c.readIntegrationLaunch(ctx, permit)
		if err != nil || m.State != "READY" {
			failed = ErrHold
			continue
		}
		err = maintainIntegrationWorker(ctx, m.ApprovalID, liveIntegrationMaintenance{})
		if err != nil && !errors.Is(err, ErrHold) {
			failed = err
		}
	}
	return after, failed
}

func maintainIntegrationWorker(ctx context.Context, id string, b integrationMaintenanceBackend) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !digestPattern.MatchString(id) || b == nil {
		return ErrHold
	}
	runtime, err := b.Status(ctx, id)
	if err != nil {
		return err
	}
	if runtime.Claim.ApprovalID != id || runtime.Launch.ApprovalID != id || !sameIntegrationClaim(runtime.Claim, runtime.Launch.Claim) || runtime.Worker.Pin != runtime.Launch.Pin || len(runtime.Worker.Launches) != 1 || runtime.Worker.Launches[0].ID != runtime.Launch.LaunchID {
		return ErrHold
	}
	if runtime.Claim.State == "RELEASED" {
		return b.Retire(ctx, id)
	}
	if runtime.Claim.State == "FAILED" {
		return nil
	}
	if !runtime.Dispatched || (runtime.Claim.State != "HELD" && runtime.Claim.State != "EFFECT_INTENT") {
		return ErrHold
	}
	if runtime.Worker.State != "FENCED" {
		if runtime.Worker.Result != nil {
			// A trusted leader already persisted its child's bounded terminal result.
			// A fabricated/stale result cannot authorize stopping a live cgroup.
			if !validResult(*runtime.Worker.Result, runtime.Worker) {
				return ErrHold
			}
			runtime, err = b.Fence(ctx, id)
		} else {
			// No exit result: observe the exact stopped incarnation, never signal.
			runtime, err = b.RecoverFence(ctx, id)
		}
		if err != nil {
			return err
		}
		if runtime.Worker.State != "FENCED" || runtime.Claim.ApprovalID != id {
			return ErrHold
		}
	}
	// Git/result reconciliation decides success; absence of stdout/exit does not.
	claim, err := b.Recover(ctx, id)
	if err == nil {
		if claim.State != "RELEASED" || !sameIntegrationClaim(claim, runtime.Claim) {
			return ErrHold
		}
		return b.Retire(ctx, id)
	}
	if !errors.Is(err, ErrHold) {
		return err
	}
	// The abort path independently proves fresh stopped fencing and no effect.
	// ATTEMPT or ambiguous Git stays HOLD; failed work never becomes success.
	claim, err = b.Abort(ctx, id)
	if err != nil {
		return err
	}
	if claim.State != "FAILED" || !sameIntegrationClaim(claim, runtime.Claim) {
		return ErrHold
	}
	return nil
}

func RunIntegrationMaintenance(ctx context.Context, report func(error)) {
	runReadonlyMaintenance(ctx, 30*time.Second, MaintainIntegrationWorkers, report)
}
