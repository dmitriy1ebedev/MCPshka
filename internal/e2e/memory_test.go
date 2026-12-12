package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/memory"
)

// E2E-08 (MCP-327): пакеты 50/100/500 фрагментов архива чатов через
// MCP-транспорт: полнота, без дублей, разрыв сессии и повтор записи с тем же
// ключом не теряют и не удваивают; ответ укладывается в бюджет.
func TestE2E08MemoryInboxOverTransport(t *testing.T) {
	for _, total := range []int{50, 100, 500} {
		t.Run(fmt.Sprint(total), func(t *testing.T) {
			s := newStand(t)
			seedInbox(t, s.manager.StateDir(), total)
			cs := s.connect()
			defer func() { cs.Close() }()
			seen := map[string]bool{}
			written, calls := 0, 0
			var lastArgs map[string]any
			for round := 0; ; round++ {
				var r struct {
					Hits []struct {
						ID     string `json:"id"`
						Source string `json:"source"`
						Body   string `json:"body"`
					} `json:"hits"`
					Pending *int  `json:"pending_remaining"`
					More    *bool `json:"has_more"`
				}
				size, e := call(t, cs, "memory_recall", map[string]any{"text": "", "inbox": true, "limit": 50}, &r)
				calls++
				if e != "" {
					t.Fatalf("recall: %s", e)
				}
				if size > 256*1024 {
					t.Fatalf("reply %d bytes exceeds transport budget", size)
				}
				if r.Pending == nil || r.More == nil {
					t.Fatal("recall lost pending_remaining/has_more")
				}
				if len(r.Hits) == 0 {
					if *r.Pending != 0 || *r.More {
						t.Fatalf("empty batch but pending=%d more=%v", *r.Pending, *r.More)
					}
					break
				}
				if round > total {
					t.Fatal("no progress")
				}
				for i, h := range r.Hits {
					id := h.Source
					if id == "" {
						id = h.ID
					}
					if seen[id] {
						t.Fatalf("chunk %s served twice", id)
					}
					seen[id] = true
					recs := []map[string]any{}
					if i%3 != 0 {
						recs = append(recs, map[string]any{"kind": "fact", "title": "e2e " + id, "body": "итог фрагмента " + id})
						written++
					}
					args := map[string]any{"inbox_source": id, "inbox_records": recs, "idempotency_key": "e2e-" + id}
					if _, e := call(t, cs, "memory_write", args, nil); e != "" {
						t.Fatalf("write %s: %s", id, e)
					}
					calls++
					lastArgs = args
				}
				// Обрыв клиента между пакетами: новая сессия и повтор последней
				// записи с тем же ключом не должны ничего удвоить.
				cs.Close()
				cs = s.connect()
				if _, e := call(t, cs, "memory_write", lastArgs, nil); e != "" {
					t.Fatalf("replay after reconnect: %s", e)
				}
			}
			if len(seen) != total {
				t.Fatalf("covered %d of %d", len(seen), total)
			}
			st, err := memory.Open(s.manager.StateDir())
			if err != nil {
				t.Fatal(err)
			}
			rep, err := st.Inbox(context.Background())
			if err != nil || rep.Pending != 0 || rep.Distilled+rep.Skipped != total || rep.Records != written {
				t.Fatalf("coverage %+v (written %d) %v", rep.InboxCoverage, written, err)
			}
			n, err := st.Count(context.Background())
			if err != nil || n["own"] != written {
				t.Fatalf("records %v, want %d own: %v", n, written, err)
			}
			t.Logf("total=%d calls=%d written=%d", total, calls, written)
		})
	}
}

// seedInbox writes a Claude export with total chunks of ~6000 Cyrillic chars.
func seedInbox(t *testing.T, stateDir string, total int) {
	t.Helper()
	type msg struct {
		Sender    string `json:"sender"`
		Text      string `json:"text"`
		CreatedAt string `json:"created_at"`
		UUID      string `json:"uuid"`
	}
	type conv struct {
		Name      string `json:"name"`
		UUID      string `json:"uuid"`
		CreatedAt string `json:"created_at"`
		Messages  []msg  `json:"chat_messages"`
	}
	convs := make([]conv, total)
	text := strings.Repeat("журнал сбоя и решение ", 260)[:5000]
	for i := range convs {
		at := fmt.Sprintf("2026-11-%02dT10:%02d:00Z", 1+i%28, i%60)
		convs[i] = conv{Name: fmt.Sprintf("беседа %d", i), UUID: fmt.Sprintf("c-%d", i), CreatedAt: at,
			Messages: []msg{{Sender: "human", Text: fmt.Sprintf("%d %s", i, text), CreatedAt: at, UUID: fmt.Sprintf("m-%d", i)}}}
	}
	dir := filepath.Join(stateDir, "memory-inbox")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Exports of 50 conversations: one 500-conversation file is a single
	// import transaction that overran the 8 s memory budget under H96 load.
	for from := 0; from < total; from += 50 {
		raw, _ := json.Marshal(convs[from:min(from+50, total)])
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("claude-%03d.json", from/50)), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	st, err := memory.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := st.InboxScan(context.Background())
	if err != nil || rep.Pending != total {
		t.Fatalf("seed: %+v %v", rep.InboxCoverage, err)
	}
}
