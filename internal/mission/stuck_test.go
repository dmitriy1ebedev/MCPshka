package mission

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/statestore"
)

func TestStuckListsOnlyLiveQuietMissions(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	put := func(id, state string, age time.Duration) {
		raw, _ := json.Marshal(map[string]any{"id": id, "state": state, "current": 2, "steps": []string{"CODE", "TEST", "BUILD"}, "updated_at": now.Add(-age)})
		if err := db.Put("missions/"+id+".json", raw); err != nil {
			t.Fatal(err)
		}
	}
	put("m-quiet", "READY", 2*time.Hour)
	put("m-fresh", "READY", time.Minute)
	put("m-done", "DONE", 5*time.Hour)
	put("m-paused", "PAUSED", 3*time.Hour)
	got, err := Stuck(db, now, StuckAfter)
	if err != nil || len(got) != 2 || !strings.HasPrefix(got[0], "m-paused PAUSED 2/3") || !strings.HasPrefix(got[1], "m-quiet READY") {
		t.Fatalf("%v %v", got, err)
	}
	if line := StuckBrief(db, now); !strings.Contains(line, "Миссии ждут чат: 2") {
		t.Fatal(line)
	}
}
