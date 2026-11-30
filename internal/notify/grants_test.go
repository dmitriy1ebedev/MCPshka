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

func TestCurrentGrantReplacesExpiredWindow(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	owner, oldID, newID := "openai-tunnel", "fc7cc86404466b5090e028f09676952b", "0123456789abcdef0123456789abcdef"
	if err := ObserveCurrentGrant(ctx, db, oldID, owner, "expired", &now, now); err != nil {
		t.Fatal(err)
	}
	if len(openEvents(t, db)) != 1 {
		t.Fatal("expired current window was not reported")
	}
	end := now.Add(24 * time.Hour)
	if err := ObserveCurrentGrant(ctx, db, newID, owner, "active", &end, now); err != nil {
		t.Fatal(err)
	}
	if len(openEvents(t, db)) != 0 {
		t.Fatal("old expiry survived renewal")
	}
	warn := end.Add(-GrantWarn)
	if err := ObserveCurrentGrant(ctx, db, newID, owner, "active", &end, warn.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(openEvents(t, db)) != 0 {
		t.Fatal("warned before the two-hour threshold")
	}
	if err := ObserveCurrentGrant(ctx, db, newID, owner, "active", &end, warn); err != nil {
		t.Fatal(err)
	}
	e := openEvents(t, db)["face-id-window/"+owner+"/"+newID+"/soon"]
	if e.Ref == nil || e.Ref.ID != newID || e.Ref.Kind != "face-id-renewal" {
		t.Fatal("renewed window did not get an independent warning", e)
	}
}

func TestGrantWindowWarnsThenEnds(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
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
	probe := func(context.Context, AdminChallenge) (string, *time.Time, error) { return state, &expires, nil }
	if err := ObserveGrants(context.Background(), db, probe, now); err != nil {
		t.Fatal(err)
	}
	if len(openEvents(t, db)) != 0 {
		t.Fatal("fresh window must stay silent")
	}
	key := "face-id-window/" + c.Owner + "/" + c.ID
	soonAt := expires.Add(-GrantWarn)
	_ = ObserveGrants(context.Background(), db, probe, soonAt)
	ev := openEvents(t, db)
	if e, ok := ev[key+"/soon"]; !ok || !strings.Contains(e.Message, "11:00") {
		t.Fatalf("no warning before the end: %+v", ev)
	}
	state = "expired"
	_ = ObserveGrants(context.Background(), db, probe, expires.Add(time.Minute))
	ev = openEvents(t, db)
	if _, ok := ev[key+"/soon"]; ok {
		t.Fatal("warning must close once the window ended")
	}
	if e, ok := ev[key+"/ended"]; !ok || e.Severity != "BLOCKED" {
		t.Fatalf("no ended event: %+v", ev)
	}
	// A new window replaces the old one: the old record goes, events close.
	state = "closed"
	_ = ObserveGrants(context.Background(), db, probe, expires.Add(2*time.Minute))
	n := 0
	_ = db.ScanContext(context.Background(), grantPrefix, func(string, []byte) error { n++; return nil })
	if len(openEvents(t, db)) != 0 {
		t.Fatal("closed window still has open events")
	}
	if n != 0 {
		t.Fatal("closed grant kept")
	}
}
