package memory

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

const distillFixture = `[{"kind":"decision","title":"Choose sqlite","body":"Keep configuration local.","questions":["Which store for configuration?"]},{"kind":"lesson","title":"Persist the cursor","body":"Checkpoint after writes.","questions":["How do imports resume?"]}]`

func TestDistillNightKeepsFailedChunksPending(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	clock := time.Date(2026, 12, 2, 3, 0, 0, 0, time.Local)
	s.now = func() time.Time { return clock }
	addDistillChunks(t, s, 5)
	replies := []string{distillFixture, "[]", strings.Replace(distillFixture, "lesson", "reminder", 1), "", distillFixture + " trailing"}
	calls := 0
	ask := func(_ context.Context, purpose, prompt, body string) (string, error) {
		t.Helper()
		if purpose != "memory.distill" || prompt == "" || strings.Contains(body, "ghp_abcdefghijklmnopqrstuvwxyz0123456789") {
			t.Fatal("unexpected model input")
		}
		reply := replies[calls]
		calls++
		if reply == "" {
			return "", errors.New("provider unavailable")
		}
		return reply, nil
	}
	load := func() float64 { return 0 }
	rep, err := s.distillNight(ctx, nil, ask, load)
	if err != nil || rep.Attempted != 5 || rep.Distilled != 1 || rep.Skipped != 1 || rep.Failed != 3 {
		t.Fatalf("%+v %v", rep, err)
	}
	audit, err := s.Audit(ctx)
	if err != nil || audit.Inbox.Pending != 3 || audit.Inbox.Distilled != 1 || audit.Inbox.Skipped != 1 || audit.Inbox.Records != 2 {
		t.Fatalf("audit inbox %+v %v", audit.Inbox, err)
	}
	check := func(store *Store) {
		t.Helper()
		records, err := store.Recent(ctx, 10)
		if err != nil || len(records) != 2 {
			t.Fatalf("unexpected records: %d %v", len(records), err)
		}
		for _, record := range records {
			r, err := store.Inspect(ctx, record.ID)
			want := "Which store for configuration?"
			if record.Kind == "lesson" {
				want = "How do imports resume?"
			}
			if err != nil || r.Source != "chat:00" || len(r.Questions) != 1 || r.Questions[0] != want {
				t.Fatalf("record questions %+v %v", r, err)
			}
		}
	}
	check(s)
	var exported bytes.Buffer
	if _, err := s.Export(ctx, &exported); err != nil {
		t.Fatal(err)
	}
	restored := store(t)
	if _, err := restored.Import(ctx, &exported, false); err != nil {
		t.Fatal(err)
	}
	check(restored)
	if rep, err := s.distillNight(ctx, nil, ask, load); err != nil || rep.Attempted != 0 {
		t.Fatalf("duplicate sends: %+v %v", rep, err)
	}
	clock = clock.AddDate(0, 0, 1)
	if rep, err := s.distillNight(ctx, nil, func(context.Context, string, string, string) (string, error) {
		return "[]", nil
	}, load); err != nil || rep.Attempted != 3 || rep.Inbox.Pending != 0 {
		t.Fatalf("new night: %+v %v", rep, err)
	}
}

func TestDistillNightBudgetAndPauses(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 13, 0, 0, 0, time.Local)
	s.now = func() time.Time { return now }
	addDistillChunks(t, s, 22)
	load := 0.0
	loadPerCPU := func() float64 { return load }
	calls := 0
	ask := func(context.Context, string, string, string) (string, error) {
		calls++
		load = 1.51
		return "[]", nil
	}
	if rep, err := s.distillNight(ctx, nil, ask, loadPerCPU); err != nil || rep.Pause != "outside_night_window" || calls != 0 {
		t.Fatalf("daytime: %+v %v", rep, err)
	}
	now = now.Add(-10 * time.Hour)
	if rep, err := s.distillNight(ctx, nil, ask, loadPerCPU); err != nil || rep.Pause != "host_load" || calls != 1 {
		t.Fatalf("load pause: %+v %v", rep, err)
	}
	load = 0
	failing := func(context.Context, string, string, string) (string, error) {
		calls++
		return "", errors.New("provider unavailable")
	}
	for i := 0; i < 5; i++ {
		rep, err := s.distillNight(ctx, nil, failing, loadPerCPU)
		if err != nil || rep.Attempted > distillBatch {
			t.Fatalf("batch: %+v %v", rep, err)
		}
	}
	if calls != nightLimit {
		t.Fatalf("spent %d nightly attempts", calls)
	}
}

func TestDistillRejectsInvalidResponse(t *testing.T) {
	rec := `{"kind":"fact","title":"test","body":"body","questions":["question"]}`
	for _, payload := range []string{
		"null", `{"records":[]}`, `[null]`, `[{}]`, "[] {}", "[" + strings.Repeat(rec+",", 5) + rec + "]",
		"[" + rec + "," + rec + "]",
		"[" + strings.Replace(rec, `"kind":"fact"`, `"kind":"fact","kind":"decision"`, 1) + "]",
		"[" + strings.Replace(rec, `"kind":"fact"`, `"kind":"fact","source":"owner"`, 1) + "]",
		"[" + strings.Replace(rec, `["question"]`, `[null]`, 1) + "]",
		"[" + strings.Replace(rec, `"body":"body"`, `"body":"`+strings.Repeat("ж", 601)+`"`, 1) + "]",
	} {
		if _, err := parseDistill(payload); err == nil {
			t.Fatalf("accepted %q", payload)
		}
	}
}

func addDistillChunks(t *testing.T, s *Store, n int) {
	t.Helper()
	q := inboxSchema + "\n"
	for i := range n {
		q += fmt.Sprintf("INSERT INTO mem_inbox(id,file,title,text,at) VALUES('chat:%02d','fixture','fixture','owner: ghp_abcdefghijklmnopqrstuvwxyz0123456789','2026-12-01');\n", i)
	}
	if _, err := s.exec(context.Background(), q); err != nil {
		t.Fatal(err)
	}
}

// A GigaChat draft never replaces an existing record, canon or not (02.12:
// it returned valid JSON but distorted facts).
func TestDistillNightNeverReplacesExistingRecord(t *testing.T) {
	for _, canon := range []bool{true, false} {
		s := store(t)
		ctx := context.Background()
		s.now = func() time.Time { return time.Date(2026, 12, 2, 3, 0, 0, 0, time.Local) }
		existing, _, err := s.Write(ctx, Record{Kind: "lesson", Title: "Persist the cursor", Body: "Owner-provided memory.", Canon: canon})
		if err != nil {
			t.Fatal(err)
		}
		addDistillChunks(t, s, 1)
		report, err := s.distillNight(ctx, nil, func(context.Context, string, string, string) (string, error) {
			return distillFixture, nil
		}, func() float64 { return 0 })
		if err != nil || report.Failed != 0 || report.Inbox.Pending != 0 {
			t.Fatalf("canon=%v: %+v %v", canon, report, err)
		}
		records, err := s.Recent(ctx, 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range records {
			if r.Title == "Persist the cursor" && r.ID != existing.ID {
				t.Fatalf("canon=%v: draft replaced the record: %+v", canon, r)
			}
			if r.ID != existing.ID && (r.Canon || !slices.Contains(r.Tags, "gigachat-draft")) {
				t.Fatalf("canon=%v: draft not marked: %+v", canon, r)
			}
		}
	}
}
