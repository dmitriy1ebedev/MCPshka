package mission

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"time"

	"mcpshka/internal/evidence"
)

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
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	const cursorKey = "mission-maintenance/v1/cursor"
	previous, err := c.db.Get(cursorKey)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	keys, err := c.db.ListPage(ctx, "missions/", string(previous), 1)
	if err != nil {
		return err
	}
	if len(keys) == 0 {
		keys, err = c.db.ListPage(ctx, "missions/", "", 1)
		if err != nil || len(keys) == 0 {
			return err
		}
	}
	key := keys[0]
	var won bool
	if previous == nil {
		won, err = c.db.PutIfAbsent(cursorKey, []byte(key))
	} else {
		won, err = c.db.Replace(cursorKey, previous, []byte(key))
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
	before, _ := json.Marshal(s)
	if err := c.refresh(ctx, &s, true); err != nil {
		return err
	}
	after, _ := json.Marshal(s)
	if string(before) == string(after) {
		return nil
	}
	_, err = c.save(s, old, "reconcile", "existing task receipts and acceptance")
	return err
}
