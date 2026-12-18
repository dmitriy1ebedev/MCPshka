package systemdsvc

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreparationResultResetsOnlyAfterReadingAndSaving(t *testing.T) {
	// CI runners hand out temp dirs with other modes (SourceCraft, 30.11).
	dir := filepath.Join(t.TempDir(), "results")
	if err := os.Mkdir(dir, 0700); err != nil || os.Chmod(dir, 0700) != nil {
		t.Fatal(err)
	}
	r := PreparationResult{Dir: dir, Unit: "mcpshka-integration-admin-" + strings.Repeat("a", 32)}
	read := false
	resets := 0
	want := `{"state":"FAILED","log_excerpt":"read from journal"}`
	errRead := errors.New("result unavailable")
	if _, err := r.finish(func() ([]byte, error) { return nil, errRead }, func(string) { t.Fatal("reset after read error") }); !errors.Is(err, errRead) {
		t.Fatalf("read error: %v", err)
	}
	reset := func(unit string) {
		resets++
		raw, err := r.Load()
		if unit != r.Unit+".service" || !read || err != nil || string(raw) != want {
			t.Fatalf("reset before result was saved: %s %s %v", unit, raw, err)
		}
	}
	raw, err := r.finish(func() ([]byte, error) {
		read = true
		return []byte(want), nil
	}, reset)
	if err != nil || string(raw) != want || resets != 1 {
		t.Fatalf("result = %s, %v, resets = %d", raw, err, resets)
	}
	raw, err = r.finish(func() ([]byte, error) {
		t.Fatal("terminal result should replay after the unit was reset")
		return nil, nil
	}, reset)
	if err != nil || string(raw) != want {
		t.Fatalf("replayed result = %s, %v", raw, err)
	}
}
