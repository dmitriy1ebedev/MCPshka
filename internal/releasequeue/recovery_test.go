package releasequeue

import (
	"context"
	"encoding/json"
	"errors"
	"mcpshka/internal/authn"
	"mcpshka/internal/statestore"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReleaseQueueLostApplyReplyColdTickNeverRepeatsInstall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := statestore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	item := Item{Version: "0.12.9", Commit: strings.Repeat("a", 40), Stage: "APPLY", Identity: authn.Identity{ID: "owner"}, CreatedAt: now}
	raw, _ := json.Marshal(item)
	if err = db.Put(Prefix+item.Version+".json", raw); err != nil {
		t.Fatal(err)
	}
	applied := 0
	call := func(_ context.Context, name string, args map[string]any) (map[string]any, error) {
		switch name {
		case "admin_session_status":
			return map[string]any{"state": "active", "id": "grant"}, nil
		case "release_apply_status":
			if applied > 0 {
				return map[string]any{"state": "APPLYING"}, nil
			}
			return map[string]any{"state": "NOT_STARTED"}, nil
		case "release_apply":
			applied++
			return nil, errors.New("lost reply after accepted install")
		}
		t.Fatal(name)
		return nil, nil
	}
	w := Watcher{DB: db, Now: func() time.Time { return now }, Call: call}
	w.Tick(context.Background())
	cold, err := statestore.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	restarted := Watcher{DB: cold, Now: func() time.Time { return now.Add(time.Minute) }, Call: call}
	restarted.Tick(context.Background())
	if applied != 1 {
		t.Fatal("install replayed", applied)
	}
	got, err := Load(context.Background(), cold)
	if err != nil || len(got) != 1 || got[0].Stage != "APPLY" || !strings.Contains(got[0].Detail, "installing") {
		t.Fatal(got, err)
	}
}
