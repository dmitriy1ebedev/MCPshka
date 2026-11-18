package freellm

import (
	"context"
	"errors"
	"fmt"
)

func (c *Conveyor) Decide(ctx context.Context, ids []string, reject string, accept func([]Fix) error) ([]Fix, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	all, err := c.List()
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 || len(ids) > 20 {
		return nil, errors.New("1..20 card ids required")
	}
	wanted := map[string]bool{}
	for _, id := range ids {
		if wanted[id] {
			return nil, errors.New("duplicate card")
		}
		wanted[id] = true
	}
	selected := []Fix{}
	for _, f := range all {
		if wanted[f.Card] {
			if f.State != "green" {
				return nil, errors.New("only green branches can be reviewed")
			}
			selected = append(selected, f)
		}
	}
	if len(selected) != len(ids) {
		return nil, errors.New("unknown fix card")
	}
	if reject == "" {
		if accept == nil {
			return nil, errors.New("release branch required")
		}
		if err := accept(selected); err != nil {
			return nil, err
		}
	}
	for i := range selected {
		f := &selected[i]
		f.State = "accepted"
		note := "FreeLLM: reviewed and accepted for release; commit " + f.Commit
		if reject != "" {
			f.State, f.Reason = "rejected", reject
			note = "FreeLLM: rejected: " + reject
		}
		var updated any
		if err := c.call(ctx, "issue_update", map[string]any{"id": f.Card, "append": note, "idempotency_key": "freellm:" + f.Card + ":" + f.Commit + ":" + f.State}, &updated); err != nil {
			return selected, err
		}
		if err := c.save(*f); err != nil {
			return selected, err
		}
	}
	return selected, nil
}
func Brief(dir string) string {
	c := Conveyor{Dir: dir}
	all, err := c.List()
	if err != nil {
		return "FreeLLM: очередь требует проверки"
	}
	if len(all) == 0 {
		return ""
	}
	green, blocked := 0, 0
	for _, f := range all {
		if f.State == "green" {
			green++
		}
		if f.State == "blocked" || f.State == "testing" || f.State == "dispatching_test" {
			blocked++
		}
	}
	return fmt.Sprintf("FreeLLM: зелёных веток %d, ждут проверки %d · fixes_review", green, blocked)
}
