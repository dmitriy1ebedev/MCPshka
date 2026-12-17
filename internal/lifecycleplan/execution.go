package lifecycleplan

import (
	"context"
	"errors"
	"time"
)

type Effect string

const (
	Observed      Effect = "OBSERVED"
	NotDispatched Effect = "NOT_DISPATCHED"
	Unknown       Effect = "UNKNOWN"
	Verified      Effect = "VERIFIED"
)

type RecoveryProof struct {
	PlanDigest string
	Deadline   time.Time
	Armed      bool
}

// Authority must be implemented in the protected backend, not by the caller.
// Claim independently validates an exact owner grant and pins a single,
// durable target claim. An unresolved claim must never authorize a replay.
// Recovery reads the independent host recovery state, not the arm reply.
// Apply addresses the pinned identity and must recheck the claim and, on
// stop, independently enforce the armed deadline at the destructive boundary.
// Finish persists the outcome after cancellation; UNKNOWN remains fenced for
// reconciliation. Expiration/failed authority must be fail-closed.
type Authority interface {
	Observe(context.Context, Target) (Inventory, error)
	Claim(context.Context, Plan, string) (string, error)
	ArmRecovery(context.Context, Plan, string) error
	Recovery(context.Context, Plan, string) (RecoveryProof, error)
	Apply(context.Context, Plan, string, RecoveryProof) error
	Finish(string, Effect) error
}

// Execute orders the already-protected backend operations; it does not
// supply a backend or a privileged route. A dispatch error is never a retry.
func Execute(ctx context.Context, p Plan, approvalRef string, authority Authority) (Effect, error) {
	return execute(ctx, p, approvalRef, authority, time.Now)
}

func execute(ctx context.Context, p Plan, approvalRef string, authority Authority, now func() time.Time) (effect Effect, err error) {
	if authority == nil {
		return NotDispatched, errors.New("protected lifecycle authority unavailable")
	}
	verify := func() error {
		fresh, e := authority.Observe(ctx, p.Request.Target)
		if e != nil {
			return e
		}
		return Verify(p, fresh)
	}
	if !p.ConfirmRequired {
		if e := verify(); e != nil {
			return NotDispatched, e
		}
		return Observed, nil
	}
	if approvalRef == "" {
		return NotDispatched, errors.New("owner approval required")
	}
	claim, e := authority.Claim(ctx, p, approvalRef)
	if e != nil {
		return NotDispatched, e
	}
	if claim == "" {
		return NotDispatched, errors.New("durable claim missing")
	}
	defer func() {
		if e := authority.Finish(claim, effect); e != nil {
			if effect == Verified {
				effect = Unknown
			}
			err = errors.Join(err, e)
		}
	}()
	if e := verify(); e != nil {
		return NotDispatched, e
	}
	var recovery RecoveryProof
	if p.Request.Action == "stop" {
		if e := authority.ArmRecovery(ctx, p, claim); e != nil {
			return NotDispatched, e
		}
		recovery, e = authority.Recovery(ctx, p, claim)
		if e != nil {
			return NotDispatched, e
		}
		if e := verify(); e != nil {
			return NotDispatched, e
		}
		remaining := recovery.Deadline.Sub(now())
		if !recovery.Armed || recovery.PlanDigest != p.Digest ||
			remaining < 15*time.Second || remaining > time.Duration(p.Request.RecoverySeconds)*time.Second {
			return NotDispatched, errors.New("independent recovery is unverified or deadline unsafe")
		}
	}
	if e := ctx.Err(); e != nil {
		return NotDispatched, e
	}
	if e := authority.Apply(ctx, p, claim, recovery); e != nil {
		return Unknown, e
	}
	fresh, e := authority.Observe(ctx, p.Request.Target)
	if e != nil {
		return Unknown, e
	}
	s, ok := fresh[p.Request.Target]
	want := "running"
	if p.Request.Action == "stop" {
		want = "stopped"
	}
	if !ok || s.Identity != p.Identity || s.State != want || s.Generation == "" ||
		(p.Request.Action == "restart" && s.Generation == p.Generation) {
		return Unknown, errors.New("requested lifecycle effect not verified")
	}
	return Verified, nil
}
