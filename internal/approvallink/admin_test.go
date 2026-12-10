package approvallink

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestActiveAdminFiltersWindowGeneration(t *testing.T) {
	dir := t.TempDir()
	now := time.Now().UTC()
	for i, generation := range []int{9, 8, 9} {
		id := strings.Repeat(string(rune('a'+i)), 32)
		expires := now.Add(time.Minute)
		if i == 2 {
			expires = now
		}
		raw, err := json.Marshal(map[string]any{
			"id": id, "policy": "v1", "scope": "admin", "owner": "owner-a", "generation": generation, "expires_at": expires,
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "passkey-"+id+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	got := ActiveAdmin(dir, "admin", "v1", 9, now, func(path string, _ int) ([]byte, error) { return os.ReadFile(path) })
	if len(got) != 1 || got[0].Owner != "owner-a" || got[0].ApprovalURL != "/approval/"+strings.Repeat("a", 32) {
		t.Fatalf("pending: %+v", got)
	}
}
