package train

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/cardlane"
	"mcpshka/internal/statestore"
)

func TestTrainSchedule(t *testing.T) {
	zone := time.FixedZone("MSK", 3*60*60)
	night := time.Date(2026, 12, 2, 3, 0, 0, 0, zone)
	yesterday := night.AddDate(0, 0, -1)
	before := night.Add(-time.Second)
	cases := []struct {
		name            string
		now, last, next time.Time
		cards           int
		fresh           bool
		reason          string
	}{
		{"nine", before, yesterday, night, 9, true, "waiting"},
		{"ten", before, yesterday, before, 10, true, "ten_cards"},
		{"already tested", before, yesterday, night, 10, false, "waiting"},
		{"nightly", night, yesterday, night, 1, false, "nightly"},
		{"no cards", night, yesterday, night.AddDate(0, 0, 1), 0, false, "no_cards"},
		{"already tonight", night, night, night.AddDate(0, 0, 1), 1, false, "waiting"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			next, reason := Schedule(tc.now, tc.last, tc.cards, tc.fresh)
			if !next.Equal(tc.next) || reason != tc.reason {
				t.Fatalf("%v %s", next, reason)
			}
		})
	}
}

func TestTrainBisectsOneRegression(t *testing.T) {
	for _, n := range []int{1, 10} {
		cards := make([]Card, n)
		for i := range cards {
			cards[i].ID = fmt.Sprint(i)
		}
		for culprit := range cards {
			var search Search
			for step := 1; ; step++ {
				red := !slices.Contains(search.Exclusions(cards), cards[culprit])
				got, err := search.Observe(red, n)
				if err != nil || step > 7 {
					t.Fatalf("%d: regression %d, step %d: %v", n, culprit, step, err)
				}
				if got >= 0 {
					if got != culprit || n == 1 && step != 3 {
						t.Fatalf("got %d after %d steps, want %d", got, step, culprit)
					}
					break
				}
			}
		}
	}
}

func TestTrainBisectStopsWithoutSingleRepair(t *testing.T) {
	cards := []Card{{ID: "a"}, {ID: "b"}}
	for _, sc := range []struct {
		name string
		red  func([]Card) bool
	}{
		{"zero", func([]Card) bool { return false }},
		{"persistent base", func([]Card) bool { return true }},
		{"two regressions", func(excluded []Card) bool { return len(excluded) < 2 }},
	} {
		t.Run(sc.name, func(t *testing.T) {
			var search Search
			for step := 0; step < 6; step++ {
				culprit, err := search.Observe(sc.red(search.Exclusions(cards)), len(cards))
				if culprit >= 0 {
					t.Fatalf("false culprit %d", culprit)
				}
				if err != nil {
					return
				}
			}
			t.Fatal("search did not stop")
		})
	}
}

func TestTrainJournalThresholdAndReplay(t *testing.T) {
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	j := Journal{db}
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 19, 0, 0, 123, time.UTC)
	commit := strings.Repeat("a", 40)
	for i := 0; i <= 11; i++ {
		id := ""
		if i != 0 {
			id = fmt.Sprintf("MCP-%03d", min(i, 10))
		}
		if err := cardlane.RecordInstalled(db, fmt.Sprintf("0.19.%d", i), id, commit, now.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	st, cards, err := j.Status(ctx, now, "0.19.11")
	if err != nil || st.Cards != 10 || st.Reason != "ten_cards" || cards[9].Version != "0.19.11" {
		t.Fatalf("%+v %v %v", st, cards, err)
	}
	r, err := j.Start(ctx, now, st.Last, "owner", "key", "manual", cards, nil)
	if err != nil {
		t.Fatal(err)
	}
	same, err := j.Start(ctx, now, st.Last, "owner", "key", "manual", nil, nil)
	if err != nil || same.ID != r.ID || len(same.Cards) != 10 {
		t.Fatalf("%+v %v", same, err)
	}
	r, before, err := j.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	r.Move(now, "RED", "example")
	if err = j.Save(r, before); err != nil {
		t.Fatal(err)
	}
	if _, err = j.Start(ctx, now, st.Last, "owner", "new", "manual", nil, nil); err != nil {
		t.Fatal(err)
	}
	same, err = j.Find(ctx, "owner", "key")
	if err != nil || same.ID != r.ID || same.Stage != "RED" || same.Events[0].At.Nanosecond() != 0 {
		t.Fatalf("%+v %v", same, err)
	}
}
