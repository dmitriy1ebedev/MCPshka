package notify

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/statestore"
)

func openEvents(t *testing.T, db *statestore.DB) map[string]Event {
	t.Helper()
	evs, err := Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]Event{}
	for _, e := range evs {
		out[e.Key] = e
	}
	return out
}

func TestGrantWindowWarnsThenEnds(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)
	c := AdminChallenge{ID: "fc7cc86404466b5090e028f09676952b", Owner: "openai-tunnel", ExpiresAt: now.Add(5 * time.Minute)}
	if err := TrackAdmin(db, c.ID, c.Owner, c.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	expires := now.Add(24 * time.Hour)
	state := "active"
	if err := PollChallenges(context.Background(), db, func(context.Context, AdminChallenge) (string, error) { return state, nil }, now); err != nil {
		t.Fatal(err)
	}
	probe := func(context.Context, AdminChallenge) (string, time.Time, error) { return state, expires, nil }
	if err := ObserveGrants(context.Background(), db, probe, now); err != nil {
		t.Fatal(err)
	}
	if len(openEvents(t, db)) != 0 {
		t.Fatal("fresh window must stay silent")
	}
	soonAt := expires.Add(-time.Hour)
	_ = ObserveGrants(context.Background(), db, probe, soonAt)
	ev := openEvents(t, db)
	if e, ok := ev["face-id-window/openai-tunnel/soon"]; !ok || !strings.Contains(e.Message, "11:00") {
		t.Fatalf("no warning before the end: %+v", ev)
	}
	state = "expired"
	_ = ObserveGrants(context.Background(), db, probe, expires.Add(time.Minute))
	ev = openEvents(t, db)
	if _, ok := ev["face-id-window/openai-tunnel/soon"]; ok {
		t.Fatal("warning must close once the window ended")
	}
	if e, ok := ev["face-id-window/openai-tunnel/ended"]; !ok || e.Severity != "BLOCKED" {
		t.Fatalf("no ended event: %+v", ev)
	}
	// A new window replaces the old one: the old record goes, events close.
	state = "closed"
	_ = ObserveGrants(context.Background(), db, probe, expires.Add(2*time.Minute))
	n := 0
	_ = db.ScanContext(context.Background(), grantPrefix, func(string, []byte) error { n++; return nil })
	if n != 0 {
		t.Fatal("closed grant kept")
	}
}
