// Package selfheal holds what one automatic root maintenance pass did; the
// broker runs it, the controller reads it (S5.LEAN: kept out of rootbroker).
package selfheal

import (
	"context"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/failure"
	"mcpshka/internal/projectlease"
)

// Result is one automatic pass: stale executor permits fenced, failed units
// reset and (S5.LEASE) dead holders' leases released with nothing to lose.
type Result struct {
	Reconciled    int                          `json:"reconciled"`
	Skipped       int                          `json:"skipped"`
	ResetFailed   int                          `json:"reset_failed"`
	Leases        projectlease.AutoStaleResult `json:"leases"`
	PermitBlocker *failure.Error               `json:"permit_blocker,omitempty"`
}

const selfHealAuthorization = "self-heal:proven-abandoned-permits:v1"

func ReconcileLeaseAndPermits(ctx context.Context, release func(time.Time) projectlease.AutoStaleResult, previewPermits func(context.Context) (executor.StalePermitPreview, error)) (Result, error) {
	out := Result{Leases: release(time.Now())}
	preview, err := previewPermits(ctx)
	if err != nil {
		out.PermitBlocker = failure.Details(err)
		if out.PermitBlocker == nil {
			out.PermitBlocker = failure.RejectedAs(failure.EvidenceMissing, "PERMIT_PREVIEW_FAILED", "executor.self_heal", "could not read stale permit evidence", err)
			out.PermitBlocker.NextSafeAction = failure.Action{Tool: "health_snapshot", Arguments: map[string]any{}}
		}
		return out, nil
	}
	out.Skipped = preview.Skipped
	if len(preview.Plan.Permits) == 0 {
		return out, nil
	}
	res, err := executor.ReconcileStalePermitsAuthority(ctx, preview.Plan, selfHealAuthorization)
	if err != nil {
		return out, err
	}
	out.Reconciled = res.Reconciled
	return out, nil
}
