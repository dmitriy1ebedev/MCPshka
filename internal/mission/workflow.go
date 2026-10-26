package mission

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"regexp"
	"time"
)

var ErrAcceptancePending = errors.New("HOLD: mission acceptance not proven; retain original workflow completion")

var workflowID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

type WorkflowEvidence struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	Fingerprint string `json:"step_fingerprint"`
	JobID       string `json:"job_id,omitempty"`
	Index       int    `json:"index"`
}

func (c *Controller) workflowEvidence(ctx context.Context, p Plan) (*WorkflowEvidence, error) {
	var wire struct {
		ID, Root, Scope, State, Fingerprint string
		JobID                               string `json:"job_id"`
		Index                               int
	}
	if err := c.read(ctx, "workflow_status", map[string]any{"id": p.WorkflowID}, &wire); err != nil {
		return nil, err
	}
	fp, err := hex.DecodeString(wire.Fingerprint)
	if err != nil || len(fp) != 32 || wire.ID != p.WorkflowID || wire.Root != p.Path || wire.Scope != p.Steps[0].ID || wire.Index < 0 || wire.Index > 11 {
		return nil, errors.New("workflow identity/scope/fingerprint mismatch: HOLD")
	}
	out := &WorkflowEvidence{ID: wire.ID, State: wire.State, Fingerprint: wire.Fingerprint, JobID: wire.JobID, Index: wire.Index}
	switch wire.State {
	case "pending", "running", "rollback", "finalizing", "done":
		return out, nil
	default:
		return out, errors.New("workflow outcome requires reconciliation: HOLD")
	}
}
func workflowMissionID(id string) string {
	sum := sha256.Sum256([]byte("workflow-mission/v1:" + id))
	return hex.EncodeToString(sum[:16])
}

// WorkflowCompleted is called after the existing executor releases its writer
// claim. It only revalidates acceptance/checkpoints; it never creates work.
func (c *Controller) WorkflowCompleted(id string) error {
	if c.db == nil || !workflowID.MatchString(id) {
		return errors.New("invalid workflow completion")
	}
	s, old, err := c.load(workflowMissionID(id))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.WorkflowID != id {
		return errors.New("mission binding changed: HOLD")
	}
	if s.State == "DONE" || s.State == "PAUSED" || s.State == "CANCELLED" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	s.State = "READY"
	if err = c.refresh(ctx, &s, true); err != nil {
		return err
	}
	_, err = c.save(s, old, "workflow_completed", "post-step workflow completion")
	if err != nil {
		return err
	}
	if s.State != "DONE" {
		return ErrAcceptancePending
	}
	return nil
}
