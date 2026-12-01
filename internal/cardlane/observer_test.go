package cardlane

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/cardflag"
	"mcpshka/internal/memory"
	"mcpshka/internal/notify"
)

func TestCardObserverMitigatesAndReportsAfterRestart(t *testing.T) {
	for _, gated := range []bool{true, false} {
		t.Run(map[bool]string{true: "flag", false: "rollback"}[gated], func(t *testing.T) {
			ctx, db, now := context.Background(), testDB(t), time.Now().UTC()
			dir := filepath.Join(t.TempDir(), "memory")
			running := "0.20.2"
			samples, rollbacks := 0, 0
			rollbackVerified := false
			observation := Observer{DB: db, Flags: cardflag.New(db), Now: func() time.Time { return now },
				Installed: func(context.Context) string { return running },
				Memory:    func() (*memory.Store, error) { return memory.Open(dir) },
				Sample: func(context.Context, Card, time.Time) (Sample, error) {
					samples++
					if samples == 1 {
						return Sample{}, nil
					}
					return Sample{Problems: []Issue{{"storage", "state", "critical"}}}, nil
				},
				Rollback:         func(context.Context, Card) error { rollbacks++; return errors.New("dispatch reply lost") },
				RollbackVerified: func(context.Context, Card, string) bool { return rollbackVerified },
			}
			card := Card{Version: "0.20.3", ID: "MCP-293", Commit: strings.Repeat("a", 40), Owner: "owner", Gated: gated}
			if err := observation.Prepare(ctx, card); err != nil {
				t.Fatal(err)
			}
			if err := observation.Prepare(ctx, card); err != nil || samples != 1 {
				t.Fatalf("duplicate baseline: %d %v", samples, err)
			}
			if err := observation.MarkInstalled(ctx, card); err == nil {
				t.Fatal("confirmed card before installation")
			}
			running = card.Version
			if err := observation.Cancel(ctx, card); err == nil {
				t.Fatal("cancelled installed card")
			}
			if err := observation.MarkInstalled(ctx, card); err != nil {
				t.Fatal(err)
			}
			if !observation.Flags.On(ctx, card.ID) {
				t.Fatal("flag not initially on")
			}
			now = now.Add(19 * time.Minute)
			if err := observation.Tick(ctx); err != nil || samples != 1 {
				t.Fatalf("sampled early: %d %v", samples, err)
			}
			restarted := observation
			restarted.Flags = cardflag.New(db)
			now = now.Add(time.Minute)
			err := restarted.Tick(ctx)
			if gated {
				if err != nil || rollbacks != 0 || restarted.Flags.On(ctx, card.ID) {
					t.Fatalf("flag mitigation: rollbacks=%d err=%v", rollbacks, err)
				}
			} else {
				if err == nil || rollbacks != 1 {
					t.Fatalf("rollback dispatch: rollbacks=%d err=%v", rollbacks, err)
				}
				if err := restarted.Tick(ctx); err != nil || rollbacks != 1 {
					t.Fatalf("rollback retried: rollbacks=%d err=%v", rollbacks, err)
				}
				running = "0.20.2"
				if err := restarted.Tick(ctx); err != nil {
					t.Fatal(err)
				}
				if item, _, err := restarted.read(ctx); err != nil || item.Result != "" {
					t.Fatalf("confirmed rollback without root evidence: %+v %v", item, err)
				}
				rollbackVerified = true
				if err := restarted.Tick(ctx); err != nil {
					t.Fatal(err)
				}
			}
			openMemory := restarted.Memory
			restarted.Memory = func() (*memory.Store, error) { return nil, errors.New("memory unavailable") }
			if err := restarted.Tick(ctx); err == nil {
				t.Fatal("notification completed without recording memory")
			}
			if events, err := notify.Open(ctx, db); err != nil || len(events) != 1 {
				t.Fatalf("notification blocked by memory outage: %v %v", events, err)
			}
			restarted.Memory = openMemory
			for range 2 {
				if err := restarted.Tick(ctx); err != nil {
					t.Fatal(err)
				}
			}
			expected := "флаг выключен"
			if !gated {
				expected = "восстановлена версия 0.20.2"
			}
			events, err := notify.Open(ctx, db)
			if err != nil || len(events) != 1 || events[0].Severity != "WARNING" || !strings.Contains(events[0].Message, expected) || !strings.Contains(events[0].Message, "storage") {
				t.Fatalf("events=%+v err=%v", events, err)
			}
			mem, err := memory.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			notes, err := mem.Recent(ctx, 2)
			if err != nil || len(notes) != 1 || notes[0].Body != events[0].Message {
				t.Fatalf("notes=%+v err=%v", notes, err)
			}
		})
	}
}

func TestCardObservationDetectsRegressions(t *testing.T) {
	before := Sample{Problems: []Issue{{"storage", "state", "warning"}}, Tools: map[string]ToolSample{"tool": {Calls: 8, P95MS: 1500}}}
	for _, test := range []struct {
		after Sample
		want  string
	}{
		{before, ""},
		{Sample{Problems: []Issue{{"storage", "state", "critical"}}}, "host_triage"},
		{Sample{Tools: map[string]ToolSample{"tool": {Calls: 5, Errors: 3}}}, "доли ошибок"},
		{Sample{Tools: map[string]ToolSample{"tool": {Calls: 5, P95MS: 3000}}}, "p95"},
		{Sample{Tools: map[string]ToolSample{"tool": {Calls: 4, Errors: 4, P95MS: 5000}}}, ""},
	} {
		got := degradation(before, test.after)
		if (test.want == "" && got != "") || !strings.Contains(got, test.want) {
			t.Errorf("degradation=%q, want %q", got, test.want)
		}
	}
}
