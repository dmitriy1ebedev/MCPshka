package executor

import (
	"context"
	"os"
	"time"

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
		return StalePermitPreview{}, err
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
	var out StalePermitResult
	var locked func(int) error
	locked = func(index int) error {
		if index < len(p.Permits) {
			return c.WithPermitLock(ctx, p.Permits[index].Pin, func() error { return locked(index + 1) })
		}
		var e error
		out, e = stalepermit.ReconcileLocked(ctx, c.db, c.read, p, authorization, time.Now().UTC(), proveStalePermit)
		return e
	}
	err = locked(0)
	return out, err
}
