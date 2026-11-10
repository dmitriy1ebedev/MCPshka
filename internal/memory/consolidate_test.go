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
	if n, _ := s.Count(ctx); n["own"] != 3 {
		t.Fatalf("own records after two runs: %v", n)
	}
}
