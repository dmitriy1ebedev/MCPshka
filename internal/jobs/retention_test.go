package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPeriodicJobRetentionKeepsEvidenceAndNewestJobs(t *testing.T) {
	m, work := testManager(t)
	m.SetLeaseGuard(func(string, string) error { return nil })
	m.SetReapReferences(func() (map[string]bool, error) { return map[string]bool{"evidence": true}, nil })
	gcFixture(t, m, work, "aged", Done, 8, "go-build1")
	gcFixture(t, m, work, "older", Done, 3, "go-build2")
	gcFixture(t, m, work, "newest", Done, 1, "go-build3")
	gcFixture(t, m, work, "evidence", Done, 9, "go-build4")
	gcFixture(t, m, work, "active", Running, 9, "go-build5")
	now := time.Now()
	if n, err := m.reap(96*time.Hour, now, 500_000_000); err != nil || n != 1 {
		t.Fatalf("age retention removed %d: %v", n, err)
	}
	path := filepath.Join(m.root, "newest")
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	limit, err := gcTreeBytes(path, info, 0)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := m.reap(96*time.Hour, now, limit); err != nil || n != 1 {
		t.Fatalf("byte retention removed %d: %v", n, err)
	}
	for _, id := range []string{"aged", "older"} {
		if _, err := os.Stat(filepath.Join(m.root, id)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected %s to be removed: %v", id, err)
		}
	}
	for _, id := range []string{"newest", "evidence", "active"} {
		if _, err := os.Stat(filepath.Join(m.root, id, "stdout.log")); err != nil {
			t.Fatal(err)
		}
	}
}
