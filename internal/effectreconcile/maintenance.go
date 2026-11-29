package effectreconcile

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"mcpshka/internal/idempotency"
)

// Maintenance observes durable receipts during the existing controller
// maintenance tick. It can settle an outcome without the original caller.
// Dispatch stays in Run, where the original tool's admission gates apply.
func Maintenance(store *idempotency.Store, backup Observe) func() error {
	cursor := ""
	return func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		page, next, err := store.PendingObservations(ctx, cursor, 4)
		if err != nil {
			return err
		}
		cursor = next
		for _, record := range page {
			if ctx.Err() != nil {
				break
			}
			var intent Intent
			if json.Unmarshal(record.Entry.Observation, &intent) != nil || intent.Attempt == 0 {
				continue
			}
			observe := Resource
			if intent.Target.Kind == "ha-backup" {
				if backup == nil {
					continue
				}
				observe = backup
			}
			obs, err := observe(ctx, intent)
			if err != nil {
				continue
			}
			var result any
			verified := disposition(intent, obs)
			switch verified.Outcome {
			case Succeeded:
				result = obs.Output
			case Failed:
				result = obs.Proof
			default:
				continue
			}
			if err := store.FinishObservation(record, result, verified.Outcome == Failed); err != nil && !errors.Is(err, idempotency.ErrConflict) {
				return err
			}
		}
		return nil
	}
}
