package executor

import (
	"context"
	"os"
	"time"

	"mcpshka/internal/failure"
	"mcpshka/internal/stalepermit"
)

type StalePermitPin = stalepermit.Entry
type StalePermitPlan = stalepermit.Plan
type StalePermitPreview = stalepermit.PreviewResult
type StalePermitResult = stalepermit.Result

func ValidStalePermitPlan(p StalePermitPlan) bool { return stalepermit.ValidPlan(p) }

// PreviewStalePermitsAuthority opens existing authority read-only. It never
// creates a lock, persists an observation, closes admission or stops a unit.
func PreviewStalePermitsAuthority(ctx context.Context) (StalePermitPreview, error) {
	c, err := openAuthority(ctx, true)
	if err != nil {
		refusal := failure.RejectedAs(failure.EvidenceMissing, "PERMIT_AUTHORITY_UNAVAILABLE", "executor.stale_permits",
			"could not open executor permit authority read-only", err)
		refusal.NextSafeAction = failure.Action{Tool: "health_snapshot", Arguments: map[string]any{}}
		return StalePermitPreview{}, refusal
	}
	return stalepermit.Preview(ctx, c.db, c.read, time.Now().UTC(), proveStalePermit)
}

// ReconcileStalePermitsAuthority holds all selected admission locks. Every
// record and OS proof is rechecked before the first write and again at its CAS.
// Each terminal transition and immutable audit receipt commit atomically.
func ReconcileStalePermitsAuthority(ctx context.Context, p StalePermitPlan, authorization string) (StalePermitResult, error) {
	if os.Geteuid() != 0 || !ValidStalePermitPlan(p) || authorization == "" {
		return StalePermitResult{}, ErrHold
	}
	c, err := OpenAuthority()
	if err != nil {
		return StalePermitResult{}, err
	}
	return stalepermit.Reconcile(ctx, c.db, c.read, c.WithPermitLock, p, authorization, proveStalePermit)
}
