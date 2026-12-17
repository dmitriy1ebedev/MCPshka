package memory

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestConsolidateFoldsDuplicatesAndSummarizesDay(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	today := time.Now()
	yesterday := time.Date(today.Year(), today.Month(), today.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, -1)
	s.now = func() time.Time { return yesterday }
	for _, r := range []Record{
		{Kind: "lesson", Project: "h96", Title: "Кулер старый", Body: "Кулер включает автоматизация HA."},
		{Kind: "lesson", Project: "h96", Title: "Кулер", Body: "Кулер включает автоматизация HA."},
		{Kind: "decision", Project: "lane", Title: "Lane 1.3.1", Body: "Статус native из path doctor."},
	} {
		if _, _, err := s.Write(ctx, r); err != nil {
			t.Fatal(err)
		}
		yesterday = yesterday.Add(time.Minute)
	}
	s.now = time.Now
	rep, err := s.Consolidate(ctx)
	if err != nil || rep.Duplicates != 1 || !strings.HasPrefix(rep.Day, "Сводка дня ") {
		t.Fatalf("consolidate: %+v %v", rep, err)
	}
	hits, _ := s.Recall(ctx, Query{Text: "кулер автоматизация"})
	for _, h := range hits {
		if h.Title == "Кулер старый" {
			t.Fatalf("duplicate still current: %+v", hits)
		}
	}
	sum, ok := s.LastSummary(ctx)
	if !ok || !strings.Contains(sum.Body, "lane: Lane 1.3.1") || !strings.Contains(sum.Body, "h96: Кулер") {
		t.Fatalf("summary: %+v %v", sum, ok)
	}
	again, err := s.Consolidate(ctx)
	if err != nil || again.Duplicates != 0 {
		t.Fatalf("second run must change nothing: %+v %v", again, err)
	}
	want := 3 // two current records and the day summary
	if today.Weekday() == time.Monday {
		want++ // and the week summary
	}
	if n, _ := s.Count(ctx); n["own"] != want {
		t.Fatalf("own records after two runs: %v", n)
	}
}

func TestConsolidateFoldsAcrossBatchesAndHistoricalLimit(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	if _, err := s.exec(ctx, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<2260)
INSERT INTO mem(id,kind,title,body,valid_from,recorded_at,tkey)
SELECT printf('seed-%d',i),'note',printf('seed %d',i),
CASE WHEN i<=2000 THEN printf('unique %d',i) ELSE 'duplicate' END,
'2026-10-01T10:00:00Z','2026-10-01T10:00:00Z',printf('seed-%d',i) FROM n;`); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local) }
	if rep, err := s.Consolidate(ctx); err != nil || rep.Duplicates != 259 || rep.Processed != 259 {
		t.Fatalf("first consolidation: %+v %v", rep, err)
	}
	rows, err := s.read(ctx, "SELECT count(*) AS n FROM mem WHERE superseded_by='seed-2260' AND valid_to IS NOT NULL;")
	if err != nil || len(rows) != 1 || rows[0]["n"] != float64(259) {
		t.Fatalf("superseded versions: %v %v", rows, err)
	}
	if rep, err := s.Consolidate(ctx); err != nil || rep.Duplicates != 0 {
		t.Fatalf("retry: %+v %v", rep, err)
	}
}

// Monday: the week summary repeats the day summary; neither is folded.
func TestConsolidateKeepsDayAndWeekSummariesOnMonday(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	monday := time.Date(2026, 11, 16, 9, 0, 0, 0, time.Local)
	s.now = func() time.Time { return monday.AddDate(0, 0, -1) }
	if _, _, err := s.Write(ctx, Record{Kind: "lesson", Project: "h96", Title: "Кулер", Body: "Кулер включает HA."}); err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return monday }
	if rep, err := s.Consolidate(ctx); err != nil || rep.Week == "" {
		t.Fatalf("first: %+v %v", rep, err)
	}
	if again, err := s.Consolidate(ctx); err != nil || again.Duplicates != 0 {
		t.Fatalf("summaries folded: %+v %v", again, err)
	}
	if sum, ok := s.LastSummary(ctx); !ok || !strings.HasPrefix(sum.Title, "Сводка дня ") {
		t.Fatalf("day summary lost: %+v %v", sum, ok)
	}
}
