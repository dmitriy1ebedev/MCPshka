// Package effectreconcile closes ambiguous synchronous mutations using the
// original idempotency receipt and an independently observed postcondition.
package effectreconcile

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"mcpshka/internal/failure"
	"mcpshka/internal/idempotency"
)

const (
	Succeeded = "SUCCEEDED"
	Failed    = "FAILED"
	Unknown   = "UNKNOWN"
)

type Intent struct {
	Owner    string
	Target   Target
	Before   string
	Attempt  int
	Finished bool
	NoEffect bool
}

type Target struct {
	Kind      string
	Name      string
	Action    string
	Provider  string
	Namespace string
	Parent    string
	Private   bool
}

type Observation struct {
	Output any
	Proof  map[string]any
	Absent bool
}

type Verdict struct {
	Outcome      string
	Proof        map[string]any
	RetryAllowed bool
}

type Observe func(context.Context, Intent) (Observation, error)

var live sync.Map

func claim(key string) (func(), bool) {
	if _, loaded := live.LoadOrStore(key, struct{}{}); loaded {
		return func() {}, false
	}
	return func() { live.Delete(key) }, true
}

func hold(operation, retryKey string) error { return holdCause(operation, retryKey, nil) }

// holdCause keeps the action's own error, so an unverified effect still says why.
func holdCause(operation, retryKey string, cause error) error {
	e := failure.NewHold(failure.FencedUnknown, "EFFECT_UNVERIFIED", operation, "the original effect could not be established", cause)
	e.NextSafeAction = failure.Action{Tool: "mutation_probe", Arguments: map[string]any{"tool": operation, "key": retryKey}}
	return e
}

func bounded(ctx context.Context, observer Observe, intent Intent) (Observation, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return observer(ctx, intent)
}

func disposition(intent Intent, obs Observation) Verdict {
	if obs.Output != nil {
		return Verdict{Outcome: Succeeded, Proof: obs.Proof}
	}
	if obs.Absent && intent.Finished && intent.NoEffect {
		if intent.Attempt >= 2 {
			return Verdict{Outcome: Failed, Proof: obs.Proof}
		}
		return Verdict{Outcome: Unknown, Proof: obs.Proof, RetryAllowed: true}
	}
	return Verdict{Outcome: Unknown}
}

// Run dispatches through the caller's existing handler. A second dispatch
// consumes the attempt before calling it. Only a finished, proven no-effect
// attempt can be retried, even if the process died before writing a result.
func Run[T any](ctx context.Context, store *idempotency.Store, key, operation, retryKey, owner string, payload any, prepare func() (Target, string, error), observer Observe, act func() (T, error)) (T, error) {
	var result T
	release, ok := claim(key)
	defer release()
	if !ok {
		return result, hold(operation, retryKey)
	}
	fp, err := idempotency.Fingerprint(operation, payload)
	if err != nil {
		return result, err
	}
	begin, err := store.Begin(key, operation, fp)
	if err != nil {
		return result, err
	}
	var intent Intent
	raw := begin.Entry.Observation
	status := idempotency.Status{Operation: operation, Fingerprint: fp}
	if begin.Fresh {
		target, before, err := prepare()
		if err != nil || ctx.Err() != nil {
			if err == nil {
				err = ctx.Err()
			}
			if drop := store.Discard(key, operation, fp); drop != nil {
				return result, hold(operation, retryKey)
			}
			return result, failure.Rejected("EFFECT_PREFLIGHT_REFUSED", operation, "effect admission was refused before dispatch", err)
		}
		intent = Intent{Owner: owner, Target: target, Before: before}
	} else {
		if begin.Entry.State == idempotency.Failed && begin.Entry.Error != "" {
			return result, errors.New("previous idempotent attempt failed: " + begin.Entry.Error)
		}
		if len(raw) == 0 && begin.Entry.State == idempotency.Completed {
			return readTerminal[T](store, key, status, operation, retryKey)
		}
		if json.Unmarshal(raw, &intent) != nil || intent.Owner != owner {
			return result, hold(operation, retryKey)
		}
		if begin.Entry.State != idempotency.Pending {
			return readTerminal[T](store, key, status, operation, retryKey)
		}
		verdict, err := settle(ctx, store, key, status, intent, observer)
		if err != nil || verdict.Outcome != Unknown || !verdict.RetryAllowed {
			if err == nil && verdict.Outcome != Unknown {
				return readTerminal[T](store, key, status, operation, retryKey)
			}
			return result, hold(operation, retryKey)
		}
	}
	if ctx.Err() != nil {
		return result, hold(operation, retryKey)
	}
	intent.Attempt++
	intent.Finished, intent.NoEffect = false, false
	pending, _ := json.Marshal(intent)
	if err := store.UpdateObservation(key, operation, fp, raw, pending); err != nil {
		return result, hold(operation, retryKey)
	}
	value, err := act()
	if err == nil {
		if err := store.Complete(key, operation, fp, value); err == nil {
			return value, nil
		}
		return result, hold(operation, retryKey)
	}
	if verified := failure.Details(err); verified != nil && verified.Class == failure.FailedVerified && verified.EffectApplied && verified.Receipt != nil {
		if saveErr := store.FailWithResult(key, operation, fp, err, verified.Receipt); saveErr != nil {
			return result, hold(operation, retryKey)
		}
		return result, err
	}
	// A refusal proven to precede any effect frees the key for the corrected
	// retry and keeps its own reason (BUG-20261103-5); no silent re-dispatch.
	if failure.IsNoEffect(err) {
		if store.Discard(key, operation, fp) == nil {
			return result, err
		}
		return result, holdCause(operation, retryKey, err)
	}
	// Only an ambiguous outcome is reconciled by observing the effect. A plain
	// error is the action's own answer: record it, as idempotency.Run did.
	var unknown interface{ UnknownOutcome() bool }
	if !errors.As(err, &unknown) || !unknown.UnknownOutcome() {
		if saveErr := store.Fail(key, operation, fp, err); saveErr != nil {
			return result, holdCause(operation, retryKey, err)
		}
		return result, err
	}
	intent.Finished = true
	raw, _ = json.Marshal(intent)
	if err := store.UpdateObservation(key, operation, fp, pending, raw); err != nil {
		return result, holdCause(operation, retryKey, err)
	}
	verdict, serr := settle(context.WithoutCancel(ctx), store, key, status, intent, observer)
	if serr == nil && verdict.Outcome != Unknown {
		return readTerminal[T](store, key, status, operation, retryKey)
	}
	return result, holdCause(operation, retryKey, err)
}

func readTerminal[T any](store *idempotency.Store, key string, s idempotency.Status, operation, retryKey string) (T, error) {
	var result T
	var value json.RawMessage
	state, err := store.ReadResult(key, s.Operation, s.Fingerprint, &value)
	if err != nil {
		return result, hold(operation, retryKey)
	}
	if state == idempotency.Failed {
		e := failure.NewHold(failure.FailedVerified, "EFFECT_ABSENT", operation, "effect absent after the allowed retry", nil)
		var proof map[string]any
		if json.Unmarshal(value, &proof) == nil {
			e.Receipt = proof
			if code, _ := proof["reason_code"].(string); code != "" {
				e.Code, e.Message, e.EffectApplied, e.Hold = code, "the recorded action failed after applying an effect", true, false
			}
		}
		return result, e
	}
	if json.Unmarshal(value, &result) != nil {
		return result, hold(operation, retryKey)
	}
	return result, nil
}

func settle(ctx context.Context, store *idempotency.Store, key string, status idempotency.Status, intent Intent, observer Observe) (Verdict, error) {
	obs, err := bounded(ctx, observer, intent)
	if err != nil {
		return Verdict{Outcome: Unknown}, nil
	}
	v := disposition(intent, obs)
	switch v.Outcome {
	case Succeeded:
		err = store.Complete(key, status.Operation, status.Fingerprint, obs.Output)
	case Failed:
		err = store.FailWithResult(key, status.Operation, status.Fingerprint, errors.New("verified effect absent after one retry"), v.Proof)
	}
	return v, err
}

// Probe observes the original caller's intent without dispatching. Old
// receipts without a pinned intent cannot be used as absence proofs.
func Probe(ctx context.Context, store *idempotency.Store, key, operation, owner string, observer Observe) (Verdict, bool) {
	status, err := store.Lookup(key)
	if err != nil || status.Operation != operation {
		return Verdict{}, false
	}
	raw, err := store.Observation(key, status)
	var intent Intent
	if err != nil || json.Unmarshal(raw, &intent) != nil || intent.Owner != owner {
		return Verdict{}, false
	}
	switch status.State {
	case idempotency.Completed:
		var result map[string]any
		_, _ = store.ReadResult(key, status.Operation, status.Fingerprint, &result)
		proof := map[string]any{"target": intent.Target.Name, "source": intent.Target.Kind}
		for _, field := range []string{"commit", "backup_id", "size_bytes", "status", "active_state", "invocation_id", "started_at", "state"} {
			if result[field] != nil {
				proof[field] = result[field]
			}
		}
		return Verdict{Outcome: Succeeded, Proof: proof}, true
	case idempotency.Failed:
		var proof map[string]any
		_, _ = store.ReadResult(key, status.Operation, status.Fingerprint, &proof)
		return Verdict{Outcome: Failed, Proof: proof}, true
	}
	release, ok := claim(key)
	defer release()
	if !ok {
		return Verdict{Outcome: Unknown}, true
	}
	verdict, err := settle(ctx, store, key, status, intent, observer)
	if err != nil {
		return Verdict{Outcome: Unknown}, true
	}
	return verdict, true
}
