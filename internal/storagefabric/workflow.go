package storagefabric

import (
	"errors"
	"time"
)

const BackupSchema = "mcpshka.backup/v1"

type Workflow struct {
	Schema         string    `json:"schema"`
	Scope          string    `json:"scope"`
	Phase          string    `json:"phase"`
	UpdatedAt      time.Time `json:"updated_at"`
	RetryPolicy    string    `json:"retry_policy"`
	Postconditions []string  `json:"postconditions"`
}

// A checkpoint records facts, never permission to replay external I/O.
func (e Engine) checkpoint(op *operation, phase string, postconditions []string) error {
	w := op.Result.Workflow
	if w == nil {
		target := op.Result.ID
		provider := op.Request.Provider
		if op.Request.Action == "backup_verify" {
			target = op.Request.Destination
			source, err := e.load(target, op.Request.Owner)
			if err != nil {
				return err
			}
			provider = source.Request.Provider
		}
		w = &Workflow{Schema: BackupSchema, Scope: "backup/" + provider + "/" + target, RetryPolicy: "same_id_receipt_only; UNKNOWN_requires_reconciliation"}
	}
	if w.Schema != BackupSchema {
		return errors.New("backup workflow schema incompatible: HOLD")
	}
	w.Phase, w.UpdatedAt, w.Postconditions = phase, time.Now().UTC(), postconditions
	op.Result.Workflow = w
	return e.save(*op)
}
