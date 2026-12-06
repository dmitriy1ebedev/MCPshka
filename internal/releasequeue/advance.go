package releasequeue

import (
	"context"
	"encoding/json"
	"time"

	"mcpshka/internal/notify"
)

func (w *Watcher) advance(ctx context.Context, cardOnly bool) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	items, err := Load(ctx, w.DB)
	if err != nil {
		return
	}
	for _, it := range items {
		if terminal(it.Stage) || it.Stage == "DISCOVERED" {
			continue
		}
		if cardOnly && it.Card == "" {
			return
		}
		key := Prefix + it.Version + ".json"
		for range 8 {
			if ctx.Err() != nil || !w.advanceStage(ctx, key) {
				break
			}
		}
		return
	}
	if !cardOnly {
		w.discover(ctx)
	}
}

func (w *Watcher) advanceStage(ctx context.Context, key string) bool {
	before, err := w.DB.GetContext(ctx, key)
	var current Item
	if err != nil || json.Unmarshal(before, &current) != nil || terminal(current.Stage) || current.Stage == "DISCOVERED" {
		return false
	}
	next := current
	next.History = append([]string(nil), current.History...)
	next.CardStages = append([]CardStage(nil), current.CardStages...)
	w.step(ctx, &next)
	changed := next.Stage != current.Stage
	if !changed {
		next.noteStep(w.Now().UTC(), current.Detail)
	}
	raw, _ := json.Marshal(next)
	var saved bool
	if next.Card != "" && terminal(next.Stage) {
		view, _ := json.Marshal(next.view())
		saved, _ = w.DB.ReplaceWithJournal(key, before, raw, cardResult+next.CardKey, view)
	} else {
		saved, _ = w.DB.Replace(key, before, raw)
	}
	if !saved {
		return false
	}
	_ = notify.Release(w.DB, next.Version, next.Stage, next.Detail, w.Now())
	if changed {
		w.announce(ctx, &next)
	}
	return changed && !terminal(next.Stage)
}
