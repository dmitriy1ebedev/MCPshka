package cardflag

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mcpshka/internal/statestore"
)

func TestCardFlagLifecycle(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	store := New(db)
	ctx := WithStore(context.Background(), store)
	const card = "MCP-293"
	if On(ctx, card) || On(context.Background(), card) {
		t.Fatal("uninstalled flag is on")
	}
	now := time.Now().UTC()
	if _, err := store.Activate(card, "0.20.1", now); err != nil {
		t.Fatal(err)
	}
	if !On(ctx, card) {
		t.Fatal("activation did not invalidate the cache")
	}
	changed := now.Add(time.Second)
	for range 2 {
		if _, err := store.Set(card, "off", "owner", "degraded", changed); err != nil {
			t.Fatal(err)
		}
	}
	if On(ctx, card) {
		t.Fatal("disable did not invalidate the cache")
	}
	if _, err := store.Activate(card, "0.20.2", changed); err != nil {
		t.Fatal(err)
	}
	flags, err := New(db).List(ctx)
	if err != nil || len(flags) != 1 {
		t.Fatalf("flags=%+v err=%v", flags, err)
	}
	flag := flags[0]
	if flag.State != "off" || flag.Actor != "owner" || flag.Reason != "degraded" || !flag.At.Equal(changed) || len(flag.History) != 2 || flag.History[0].State != "on" {
		t.Fatalf("unexpected flag history: %+v", flag)
	}
	for _, bad := range []struct{ card, state, reason string }{{"../MCP-293", "on", "valid"}, {card, "true", "valid"}, {card, "on", " "}} {
		if _, err := store.Set(bad.card, bad.state, "owner", bad.reason, now); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}
