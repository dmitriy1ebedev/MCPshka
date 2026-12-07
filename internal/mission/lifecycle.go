package mission

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"mcpshka/internal/budget"
	"mcpshka/internal/evidence"
)

// maintainBudget is one background reconcile pass at idle load (scaled by
// budget.Phase); reconcileEvery spaces re-checks of a BLOCKED mission.
const maintainBudget = 45 * time.Second

var reconcileEvery = 2 * time.Minute

// reconcileMax caps the doubled wait of an unchanged BLOCKED mission.
var reconcileMax = 30 * time.Minute

// reconcileMark is when a mission was last re-checked and how long to wait.
type reconcileMark struct {
	at   time.Time
	wait time.Duration
}

var releaseGates = []string{"engineering", "integration", "release", "deploy", "acceptance", "cleanup"}

func releaseGatesProven(gates []evidence.GateState) bool {
	for _, required := range releaseGates {
		found := false
		for _, gate := range gates {
			if gate.Gate == required && gate.State == "PASS" {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// Maintain only reconciles evidence of existing tasks. It never dispatches AI or effects.
func (c *Controller) Maintain() error {
	if c.db == nil {
		return nil
	}
	// A full preflight walks every step (capability_preflight +
	// acceptance_status each): 5 s never fit a 20-step plan, so every pass
	// timed out and the timeouts themselves degraded mission readiness (08.11).
	ctx, cancel := context.WithTimeout(context.Background(), budget.Phase(maintainBudget))
	defer cancel()
	db := c.db.ForMaintenance()
	const cursorKey = "mission-maintenance/v1/cursor"
	previous, err := db.Get(cursorKey)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	keys, err := db.ListPage(ctx, "missions/", string(previous), 1)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		keys, err = db.ListPage(ctx, "missions/", "", 1)
		if err != nil || len(keys) == 0 {
			return err
		}
	}
	key := keys[0]
	var won bool
	if previous == nil {
		won, err = db.PutIfAbsent(cursorKey, []byte(key))
	} else {
		won, err = db.Replace(cursorKey, previous, []byte(key))
	}
	if err != nil || !won {
		return err
	}
	id := strings.TrimSuffix(strings.TrimPrefix(key, "missions/"), ".json")
	s, old, err := c.load(id)
	if err != nil {
		return err
	}
	switch s.State {
	case "DONE":
		return nil
	case "PAUSED", "CANCELLED", "EXPIRED":
		if s.WorkflowID == "" {
			return nil
		}
	}
	if s.WorkflowID != "" && c.WorkflowControl != nil {
		if err := c.controlWorkflow(ctx, s, "bind"); err != nil {
			return err
		}
	}
	// A BLOCKED mission waits between re-checks; every unchanged re-check
	// doubles the wait (up to reconcileMax). 10 blocked missions re-ran a
	// full preflight each 10 s tick and held ~20% of a core (02.12).
	last, seen := c.lastReconcile.Load(id)
	if seen && s.State == "BLOCKED" {
		r := last.(reconcileMark)
		if reconcileEvery > 0 && time.Since(r.at) < r.wait {
			return nil
		}
	}
	wait := reconcileEvery
	if seen {
		if r := last.(reconcileMark); s.State == "BLOCKED" && r.wait > 0 {
			wait = r.wait
		}
	}
	c.lastReconcile.Store(id, reconcileMark{at: time.Now(), wait: wait})
	before, _ := json.Marshal(s)
	if err := c.refresh(ctx, &s, true); err != nil {
		return err
	}
	after, _ := json.Marshal(s)
	if string(before) == string(after) {
		if s.State == "BLOCKED" {
			c.lastReconcile.Store(id, reconcileMark{at: time.Now(), wait: min(2*wait, reconcileMax)})
		}
		return nil
	}
	c.lastReconcile.Store(id, reconcileMark{at: time.Now(), wait: reconcileEvery})
	_, err = c.save(s, old, "reconcile", "existing task receipts and acceptance")
	return err
}
