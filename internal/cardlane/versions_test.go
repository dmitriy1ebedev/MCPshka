package cardlane

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/statestore"
)

func testDB(t *testing.T) *statestore.DB {
	t.Helper()
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRecordRunningTrainRequiresMatchingRootSuccess(t *testing.T) {
	ctx, db, now := context.Background(), testDB(t), time.Now().UTC()
	commit := strings.Repeat("a", 40)
	for _, tc := range []struct{ installed, reported, state string }{
		{"0.20.1", "0.20.1", "SUCCEEDED"},
		{"0.20.0", "0.21.0", "SUCCEEDED"},
		{"0.20.0", "0.20.0", "APPLYING"},
		{"0.20.0", "0.20.0", "ROLLED_BACK"},
		{"0.20.0", "0.20.0", "SUCCEEDED"},
	} {
		err := RecordRunningTrain(ctx, db, tc.installed, now, func(_ context.Context, requested string) ([]byte, error) {
			if requested != tc.installed || tc.installed == "0.20.1" {
				t.Fatalf("unexpected root status lookup for %s", requested)
			}
			return json.Marshal(map[string]string{"version": tc.reported, "state": tc.state, "commit": commit})
		})
		if err != nil {
			t.Fatal(err)
		}
		raw, err := db.Get("versions/" + tc.installed)
		if tc.installed != tc.reported || tc.installed == "0.20.1" || tc.state != "SUCCEEDED" {
			if !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unverified version journaled: %+v %s %v", tc, raw, err)
			}
		} else {
			var rec VersionRecord
			if err != nil || json.Unmarshal(raw, &rec) != nil || rec.Kind != "train" || rec.Commit != commit || !rec.InstalledAt.Equal(now) {
				t.Fatalf("invalid train record: %s %v", raw, err)
			}
		}
	}
}

func TestVersionJournalAndRollbackSummary(t *testing.T) {
	ctx, db, now := context.Background(), testDB(t), time.Now().UTC()
	commit := strings.Repeat("a", 40)
	for _, item := range []struct{ version, card string }{
		{"0.19.1", "MCP-190"}, {"0.20.0", ""}, {"0.20.1", "MCP-201"}, {"0.20.3", "MCP-203"},
	} {
		if err := RecordInstalled(db, item.version, item.card, commit, now); err != nil {
			t.Fatal(err)
		}
	}
	if got := Summary(ctx, db, "0.20.3"); got != "0.20.3" {
		t.Fatalf("missing journal entry: %q", got)
	}
	if err := RecordInstalled(db, "0.20.2", "MCP-202", commit, now); err != nil {
		t.Fatal(err)
	}
	for version, want := range map[string]string{
		"0.20.3": "0.20.3 · поезд 0.20.0 + 3 карточки (MCP-201, MCP-202, MCP-203)",
		"0.20.2": "0.20.2 · поезд 0.20.0 + 2 карточки (MCP-201, MCP-202)",
		"0.20.1": "0.20.1 · поезд 0.20.0 + 1 карточка (MCP-201)",
		"0.20.0": "0.20.0",
	} {
		if got := Summary(ctx, db, version); got != want {
			t.Errorf("%s: %q, want %q", version, got, want)
		}
	}
	if err := RecordInstalled(db, "0.20.2", "MCP-202", commit, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	raw, err := db.Get("versions/0.20.2")
	var record VersionRecord
	if err != nil || json.Unmarshal(raw, &record) != nil || !record.InstalledAt.Equal(now) || record.Commit != commit || record.Kind != "card" {
		t.Fatalf("journal = %s, error = %v", raw, err)
	}
	for _, item := range []struct{ version, card string }{{"0.20.2", "MCP-999"}, {"0.20.0", "MCP-200"}, {"0.20.4", ""}, {"0.20.04", "MCP-204"}} {
		if err := RecordInstalled(db, item.version, item.card, commit, now); err == nil {
			t.Errorf("accepted %+v", item)
		}
	}
}
