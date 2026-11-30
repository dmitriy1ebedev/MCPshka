package approvallink

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestResolveAndShortestLink(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	put := func(id, scope string, created time.Time, cancelled bool) {
		raw, _ := json.Marshal(map[string]any{"id": id, "scope": scope, "created_at": created, "expires_at": created.Add(5 * time.Minute), "cancelled": cancelled})
		if err := os.WriteFile(filepath.Join(dir, "passkey-"+id+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	a := "aaaaaaaa1" + strings.Repeat("0", 23)
	b := "aaaaaaaa2" + strings.Repeat("0", 23)
	put(a, "admin", now.Add(-10*time.Minute), false)
	put(b, "admin", now.Add(-5*time.Minute), false)
	put("cccccccc"+strings.Repeat("0", 24), "other", now, false)
	put("dddddddd"+strings.Repeat("0", 24), "admin", now.Add(-2*time.Hour), false)
	s := Store{Dir: dir, PlanTTL: time.Hour, ChallengeTTL: 5 * time.Minute, Scopes: map[string]bool{"admin": true}, Read: os.ReadFile}
	if _, err := s.Resolve(a[:8], now); err == nil || !strings.Contains(err.Error(), "ambiguous") {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	if p, err := s.Resolve("latest", now); err != nil || p.ID != b {
		t.Fatalf("latest = %+v %v", p, err)
	}
	if got := s.Link("https://x", a, now); got != "https://x/approval/"+a[:9] {
		t.Fatalf("link = %s", got)
	}
	for _, bad := range []string{"cccccccc", "dddddddd", "short", "ZZZZZZZZ"} {
		if _, err := s.Resolve(bad, now); err == nil {
			t.Fatalf("%s resolved", bad)
		}
	}
	if s.Link("https://x", "bad", now) != "" {
		t.Fatal("invalid id linked")
	}
}
