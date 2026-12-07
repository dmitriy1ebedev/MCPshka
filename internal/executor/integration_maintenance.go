package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"mcpshka/internal/maintloop"
	"mcpshka/internal/protectedgit"
)

// lastReceiptPrune spaces receipt pruning: once per 6 h is plenty for a
// store that gains one receipt per integration (0.27.0 R-2).
var lastReceiptPrune atomic.Int64

// pruneIntegrationReceipts drops stale receipts of every root-born protected
// store under its integration lock. Failures only delay the next attempt.
func (c *Controller) pruneIntegrationReceipts(ctx context.Context) {
	now := time.Now()
	if last := lastReceiptPrune.Load(); last != 0 && now.Sub(time.Unix(0, last)) < 6*time.Hour {
		return
	}
	lastReceiptPrune.Store(now.UnixNano())
	entries, err := os.ReadDir(ProtectedRepositoryRoot)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasSuffix(e.Name(), ".git") {
			continue
		}
		repo, err := protectedDirectoryIdentity(filepath.Join(ProtectedRepositoryRoot, e.Name()), 0)
		if err != nil {
			continue
		}
		born, err := c.protectedRepositoryBirth(ctx, ProtectedRepositoryRoot, repo, 0)
		if err != nil {
			continue
		}
		_ = c.withIntegrationLock(ctx, born.Repository, func() error {
			_, err := protectedgit.PruneReceipts(ctx, born.Repository.CommonDir, 5, 72*time.Hour)
			return err
		})
	}
}

// settledIntegrations remembers launches whose claim is terminal (retired or
// FAILED) in this broker incarnation. Without it every 30 s sweep re-proved
// all historical launches (branch retire + many sqlite reads) and, under test
// load, hit the sweep deadline forever (DIAG ACTIVE-01, MCP-125). A restart
// forgets the memo, so each launch is still re-proved once per incarnation.
var settledIntegrations sync.Map

// integrationBackoff spaces re-checks of a launch that keeps answering HOLD
// or an error: each proof walks the whole protected .git tree, and stuck
// launches re-walked it every 30 s (~15% of a core in the broker, 02.12).
// A live launch (no error) is re-checked every sweep as before.
var integrationBackoff sync.Map // permit -> integrationWait

type integrationWait struct {
	next time.Time
	wait time.Duration
}

const (
	integrationBackoffMin = time.Minute
	integrationBackoffMax = 15 * time.Minute
)

func noteIntegrationOutcome(permit string, err error) {
	if err == nil {
		integrationBackoff.Delete(permit)
		return
	}
	wait := integrationBackoffMin
	if v, ok := integrationBackoff.Load(permit); ok {
		wait = min(2*v.(integrationWait).wait, integrationBackoffMax)
	}
	integrationBackoff.Store(permit, integrationWait{next: time.Now().Add(wait), wait: wait})
}

// integrationSweepFailures counts consecutive failed sweeps for health.
var integrationSweepFailures atomic.Int64

// IntegrationMaintenanceFailures reports consecutive failed recovery sweeps.
func IntegrationMaintenanceFailures() int64 { return integrationSweepFailures.Load() }

const (
	integrationPageSize   = 32
	integrationPerSweep   = 4
	integrationItemBudget = 20 * time.Second
	integrationSweepLimit = 75 * time.Second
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
	keys, err := c.db.ListPage(ctx, "executor/integration-launches/", after, integrationPageSize)
	if err != nil {
		return after, err
	}
	if len(keys) == 0 && after != "" {
		keys, err = c.db.ListPage(ctx, "executor/integration-launches/", "", integrationPageSize)
		if err != nil {
			return after, err
		}
	}
	if len(keys) == 0 {
		return "", nil
	}
	if after == "" {
		c.pruneIntegrationReceipts(ctx)
	}
	var failed error
	worked := 0
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return after, err
		}
		permit := strings.TrimSuffix(strings.TrimPrefix(key, "executor/integration-launches/"), ".json")
		if _, done := settledIntegrations.Load(permit); done {
			after = key
			continue
		}
		if v, ok := integrationBackoff.Load(permit); ok && time.Now().Before(v.(integrationWait).next) {
			after = key
			continue
		}
		if worked == integrationPerSweep {
			break
		}
		worked++
		after = key
		if !idPattern.MatchString(permit) {
			failed = ErrHold
			continue
		}
		m, err := c.readIntegrationLaunch(ctx, permit)
		if err != nil || m.State != "READY" {
			failed = ErrHold
			continue
		}
		// Each launch gets its own bounded budget: one slow proof no longer
		// starves the rest of the page nor the next sweep.
		item, cancel := context.WithTimeout(ctx, integrationItemBudget)
		settled, err := maintainIntegrationWorkerSettled(item, m.ApprovalID, liveIntegrationMaintenance{})
		cancel()
		if settled {
			settledIntegrations.Store(permit, struct{}{})
			integrationBackoff.Delete(permit)
		} else {
			noteIntegrationOutcome(permit, err)
		}
		if err != nil && !errors.Is(err, ErrHold) {
			failed = err
		}
	}
	return after, failed
}

func maintainIntegrationWorker(ctx context.Context, id string, b integrationMaintenanceBackend) error {
	_, err := maintainIntegrationWorkerSettled(ctx, id, b)
	return err
}

// maintainIntegrationWorkerSettled also reports whether the claim reached a
// terminal state that no later sweep can change.
func maintainIntegrationWorkerSettled(ctx context.Context, id string, b integrationMaintenanceBackend) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if !digestPattern.MatchString(id) || b == nil {
		return false, ErrHold
	}
	runtime, err := b.Status(ctx, id)
	if err != nil {
		return false, err
	}
	if runtime.Claim.ApprovalID != id || runtime.Launch.ApprovalID != id || !sameIntegrationClaim(runtime.Claim, runtime.Launch.Claim) || runtime.Worker.Pin != runtime.Launch.Pin || len(runtime.Worker.Launches) != 1 || runtime.Worker.Launches[0].ID != runtime.Launch.LaunchID {
		return false, ErrHold
	}
	if runtime.Claim.State == "RELEASED" {
		return retired(b.Retire(ctx, id))
	}
	if runtime.Claim.State == "FAILED" {
		return true, nil
	}
	if !runtime.Dispatched || (runtime.Claim.State != "HELD" && runtime.Claim.State != "EFFECT_INTENT") {
		return false, ErrHold
	}
	if runtime.Worker.State != "FENCED" {
		if runtime.Worker.Result != nil {
			// A trusted leader already persisted its child's bounded terminal result.
			// A fabricated/stale result cannot authorize stopping a live cgroup.
			if !validResult(*runtime.Worker.Result, runtime.Worker) {
				return false, ErrHold
			}
			runtime, err = b.Fence(ctx, id)
		} else {
			// No exit result: observe the exact stopped incarnation, never signal.
			runtime, err = b.RecoverFence(ctx, id)
		}
		if err != nil {
			return false, err
		}
		if runtime.Worker.State != "FENCED" || runtime.Claim.ApprovalID != id {
			return false, ErrHold
		}
	}
	// Git/result reconciliation decides success; absence of stdout/exit does not.
	claim, err := b.Recover(ctx, id)
	if err == nil {
		if claim.State != "RELEASED" || !sameIntegrationClaim(claim, runtime.Claim) {
			return false, ErrHold
		}
		return retired(b.Retire(ctx, id))
	}
	if !errors.Is(err, ErrHold) {
		return false, err
	}
	// The abort path independently proves fresh stopped fencing and no effect.
	// ATTEMPT or ambiguous Git stays HOLD; failed work never becomes success.
	claim, err = b.Abort(ctx, id)
	if err != nil {
		return false, err
	}
	if claim.State != "FAILED" || !sameIntegrationClaim(claim, runtime.Claim) {
		return false, ErrHold
	}
	return true, nil
}

func retired(err error) (bool, error) { return err == nil, err }

func RunIntegrationMaintenance(ctx context.Context, report func(error)) {
	log := maintloop.Throttle(report)
	maintloop.Run(ctx, 30*time.Second, integrationSweepLimit, MaintainIntegrationWorkers, func(err error) {
		if err == nil {
			integrationSweepFailures.Store(0)
		} else {
			integrationSweepFailures.Add(1)
		}
		log(err)
	})
}
