// Package selfheal holds what one automatic root maintenance pass did; the
// broker runs it, the controller reads it (S5.LEAN: kept out of rootbroker).
package selfheal

import (
	"context"
	"fmt"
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

func ReconcileLeaseAndPermits(ctx context.Context, release func(time.Time) projectlease.AutoStaleResult, previewPermits func(context.Context) (executor.StalePermitPreview, error)) Result {
	out := Result{Leases: release(time.Now())}
	preview, err := previewPermits(ctx)
	if err != nil {
		out.PermitBlocker = permitObservation(err, "PERMIT_PREVIEW_FAILED", "read permit evidence")
		return out
	}
	out.Skipped = preview.Skipped
	if len(preview.Plan.Permits) == 0 {
		return out
	}
	res, err := executor.ReconcileStalePermitsAuthority(ctx, preview.Plan, selfHealAuthorization)
	out.Reconciled = res.Reconciled
	if err != nil {
		out.PermitBlocker = permitObservation(err, "PERMIT_PROOF_RECHECK_FAILED", "recheck the permit plan and confirm its receipts")
	}
	return out
}

func permitObservation(err error, code, operation string) *failure.Error {
	message := fmt.Sprintf("could not %s: %v", operation, err)
	blocker := failure.NewHold(failure.EvidenceMissing, code, "executor.self_heal", message, nil)
	if code == "PERMIT_PREVIEW_FAILED" {
		blocker = failure.RejectedAs(failure.EvidenceMissing, code, "executor.self_heal", message, nil)
	}
	blocker.NextSafeAction = failure.Action{Tool: "health_snapshot", Arguments: map[string]any{}}
	return blocker
}
