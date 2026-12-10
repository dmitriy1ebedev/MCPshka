package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInboxAtomicWrite(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	id := "chat:atomic"
	if _, err := s.exec(ctx, inboxSchema+"\nINSERT INTO mem_inbox(id,file,title,text,at) VALUES('chat:atomic','test','test','test','2026-01-01T00:00:00Z');"); err != nil {
		t.Fatal(err)
	}
	records := []Record{{Kind: "fact", Title: "atomic first", Body: "first"}, {Kind: "invalid", Title: "atomic second", Body: "second"}}
	if _, err := s.InboxWrite(ctx, id, records); err == nil {
		t.Fatal("invalid batch accepted")
	}
	rep, err := s.Inbox(ctx)
	if err != nil || rep.Pending != 1 || rep.Records != 0 {
		t.Fatalf("invalid batch: %+v %v", rep, err)
	}
	n, err := s.Count(ctx)
	if err != nil || n["own"] != 0 {
		t.Fatalf("partial records: %v %v", n, err)
	}
	records[1].Kind = "fact"
	changed, err := s.InboxWrite(ctx, id, records)
	if err != nil || !changed {
		t.Fatalf("write: %v %v", changed, err)
	}
	changed, err = s.InboxWrite(ctx, id, records)
	if err != nil || changed {
		t.Fatalf("retry: %v %v", changed, err)
	}
	rep, err = s.Inbox(ctx)
	if err != nil || rep.Pending != 0 || rep.Distilled != 1 || rep.Records != 2 {
		t.Fatalf("coverage: %+v %v", rep, err)
	}
	n, err = s.Count(ctx)
	if err != nil || n["own"] != 2 {
		t.Fatalf("records: %v %v", n, err)
	}
}

func TestInboxBatchCoverage(t *testing.T) {
	for _, total := range []int{50, 100, 500} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			s := store(t)
			ctx := context.Background()
			var sql strings.Builder
			sql.WriteString(inboxSchema + "\nBEGIN IMMEDIATE;\n")
			for i := 0; i < total; i++ {
				id := fmt.Sprintf("chat:%016x", i)
				sql.WriteString("INSERT INTO mem_inbox(id,file,title,text,at) VALUES(" + lit(id) + ",'test','test'," + lit(strings.Repeat("x", inboxChunk)) + ",'2026-01-01T00:00:00Z');\n")
			}
			sql.WriteString("COMMIT;")
			if _, err := s.exec(ctx, sql.String()); err != nil {
				t.Fatal(err)
			}
			seen := map[string]bool{}
			// Full-size chunks: the reply budget, not the limit, sizes the batch.
			for remaining := total; remaining > 0; {
				r, err := RecallWith(ctx, func() (*Store, error) { return s, nil }, Query{Inbox: true, Limit: 50})
				if err != nil {
					t.Fatal(err)
				}
				n := len(r.Hits)
				if n == 0 || n > 50 || r.InboxPending == nil || *r.InboxPending != remaining || r.HasMore == nil || *r.HasMore != (remaining > n) {
					t.Fatalf("batch size=%d pending=%v more=%v remaining=%d", n, r.InboxPending, r.HasMore, remaining)
				}
				remaining -= n
				ids := make([]string, 0, n)
				for _, h := range r.Hits {
					if seen[h.ID] {
						t.Fatalf("duplicate %s", h.ID)
					}
					seen[h.ID] = true
					ids = append(ids, h.ID)
				}
				if err := s.inboxMark(ctx, "", ids); err != nil {
					t.Fatal(err)
				}
			}
			rep, err := s.Inbox(ctx)
			if err != nil || rep.Pending != 0 || rep.Skipped != total || len(seen) != total {
				t.Fatalf("coverage: %+v %v", rep, err)
			}
		})
	}
}

// TestChatArchiveDistillation: an export in memory-inbox becomes pending
// chunks; a distilled record marks its chunk, a skip closes one, coverage
// counts both, and a rescan adds nothing twice (0.11.3 item 8).
func TestChatArchiveDistillation(t *testing.T) {
	s := store(t)
	ctx := context.Background()
	inbox := filepath.Join(filepath.Dir(s.file), inboxDir)
	if err := os.MkdirAll(inbox, 0700); err != nil {
		t.Fatal(err)
	}
	claude := `[{"name":"Свет в доме","created_at":"2026-11-01T10:00:00Z","chat_messages":[{"sender":"human","text":"как включить свет"},{"sender":"assistant","text":"через ha_service_call"}]},
{"name":"Пустая","created_at":"2026-11-02T10:00:00Z","chat_messages":[{"sender":"human","text":"привет"}]}]`
	if err := os.WriteFile(filepath.Join(inbox, "claude.json"), []byte(claude), 0600); err != nil {
		t.Fatal(err)
	}
	rep, err := s.InboxScan(ctx)
	if err != nil || rep.Files != 1 || rep.Pending != 2 {
		t.Fatalf("scan: %+v %v", rep, err)
	}
	next, err := RecallWith(ctx, func() (*Store, error) { return s, nil }, Query{Inbox: true, Limit: 5})
	if err != nil || len(next.Hits) != 2 || next.Hits[0].Title != "Свет в доме" {
		t.Fatalf("next: %+v %v", next, err)
	}
	first, second := next.Hits[0].Source, next.Hits[1].Source
	if _, err := WriteWith(ctx, func() (*Store, error) { return s, nil }, WriteInput{Record: Record{Kind: "decision", Title: "Свет через HA", Body: "ha_service_call", Source: first, Questions: []string{"как включить свет"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteWith(ctx, func() (*Store, error) { return s, nil }, WriteInput{InboxSkip: []string{second}}); err != nil {
		t.Fatal(err)
	}
	rep, err = s.InboxScan(ctx)
	if err != nil || rep.Files != 0 || rep.Pending != 0 || rep.Distilled != 1 || rep.Skipped != 1 || rep.Records != 1 {
		t.Fatalf("coverage: %+v %v", rep, err)
	}
	if line := s.inboxLine(ctx); line != "" {
		t.Fatalf("nothing pending, brief must stay short: %q", line)
	}
}
