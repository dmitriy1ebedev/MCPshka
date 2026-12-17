package releasequeue

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/authn"
	"mcpshka/internal/cardflag"
	"mcpshka/internal/cardlane"
	"mcpshka/internal/statestore"
)

func TestCardQueueClaimAndReplay(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	w := Watcher{DB: db}
	encode := func(v any) []byte {
		t.Helper()
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	first := CardInput{Card: "MCP-123", IdempotencyKey: "first"}
	second := CardInput{Card: first.Card, IdempotencyKey: "second"}
	item := Item{Card: first.Card, CardKey: "first", Version: "0.20.1", Stage: "CARD_TEST"}
	claim := func(in CardInput) bool {
		t.Helper()
		ok, err := w.claimCard(item.Version, in.IdempotencyKey, encode(item), encode(cardRequest{Input: in, Version: item.Version}))
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !claim(first) || claim(second) {
		t.Fatal("active patch slot must be claimed only once")
	}
	if v, found, err := w.lookupCard("first", first); err != nil || !found || v.Stage != "CARD_TEST" {
		t.Fatalf("active replay: %+v, %v, %v", v, found, err)
	}
	changed := first
	changed.Commit = "different"
	if _, _, err := w.lookupCard("first", changed); err == nil {
		t.Fatal("same key accepted different commit")
	}
	slot := Prefix + item.Version + ".json"
	raw, err := db.Get(slot)
	if err != nil {
		t.Fatal(err)
	}
	item.Stage = "FAILED"
	ok, err := db.ReplaceWithJournal(slot, raw, encode(item), cardResult+"first", encode(item.view()))
	if err != nil || !ok {
		t.Fatalf("persist terminal result: %v, %v", ok, err)
	}
	item.Stage, item.CardKey = "CARD_TEST", "second"
	if !claim(second) {
		t.Fatal("failed pre-integration release did not free patch slot")
	}
	if v, found, err := w.lookupCard("first", first); err != nil || !found || v.Stage != "FAILED" {
		t.Fatalf("archived replay: %+v, %v, %v", v, found, err)
	}
}

func TestVerifyCardStartsObservationAndClosesExactCard(t *testing.T) {
	ctx := context.Background()
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	clock := func() time.Time { return now }
	item := &Item{Card: "MCP-123", Identity: authn.Identity{ID: "installer"}, Version: "0.20.1", PreviousVersion: "0.20.0",
		Commit: strings.Repeat("a", 40), CreatedAt: now, Stage: "VERIFY"}
	version := item.PreviousVersion
	observer := &cardlane.Observer{
		DB: db, Flags: cardflag.New(db), Now: clock,
		Installed: func(context.Context) string { return version },
		Sample: func(context.Context, cardlane.Card, time.Time) (cardlane.Sample, error) {
			return cardlane.Sample{}, nil
		},
	}
	if err := observer.Prepare(ctx, item.cardObservation()); err != nil {
		t.Fatal(err)
	}
	if observer.Flags.On(ctx, item.Card) {
		t.Fatal("flag enabled before install verification")
	}
	version = item.Version
	fixed := false
	w := &Watcher{Now: clock, CardObserver: observer, FixCard: func(card cardlane.Card) error {
		if card != item.cardObservation() || !observer.Flags.On(ctx, card.ID) {
			t.Fatalf("release to close was not verified: %+v", card)
		}
		raw, err := db.Get("versions/" + item.Version)
		var entry cardlane.VersionRecord
		if err != nil || json.Unmarshal(raw, &entry) != nil || entry.Commit != item.Commit || entry.Kind != "card" {
			t.Fatalf("version was not journaled: %q, %v", raw, err)
		}
		fixed = true
		return nil
	}, Call: func(_ context.Context, name string, _ map[string]any) (map[string]any, error) {
		switch name {
		case "release_apply_status":
			return map[string]any{"state": "INSTALLED"}, nil
		case "project_verify":
			return map[string]any{"ok": true, "rollback_version": item.PreviousVersion}, nil
		case "phase_gate":
			return map[string]any{"head": item.Commit, "verdict": "PASS"}, nil
		default:
			t.Fatalf("unexpected tool %s", name)
			return nil, nil
		}
	}}
	w.verify(ctx, item, now)
	if !fixed || item.Stage != "DONE" {
		t.Fatalf("card was not closed: %t, %s, %s", fixed, item.Stage, item.Detail)
	}
}

func TestCardReleaseTimingAndSummary(t *testing.T) {
	start := time.Unix(100, 0)
	item := Item{Card: "MCP-123", Version: "0.20.1", CreatedAt: start}
	item.move(start, "CARD_REVIEW", "")
	item.move(start.Add(12*time.Second), "CARD_TEST", "")
	item.move(start.Add(30*time.Second), "CARD_TEST", "")
	item.move(start.Add(10*time.Minute), "DONE", "")
	view := item.view()
	if len(view.CardStages) != 3 || view.CardStages[1].ElapsedSeconds != 12 || view.CardStages[2].PreviousStageSeconds != 588 {
		t.Fatalf("stage timings: %+v", view.CardStages)
	}
	if view.ExitMet == nil || !*view.ExitMet || view.Summary != "встроено как 0.20.1, флаг MCP-123" {
		t.Fatalf("unexpected completion: %+v", view)
	}
	item.UpdatedAt = item.UpdatedAt.Add(time.Nanosecond)
	if *item.view().ExitMet {
		t.Fatal("late completion counted toward Exit")
	}
}
