package releasecleanup

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCIScratchCleanupAgeAndLock(t *testing.T) {
	base := t.TempDir()
	for _, name := range []string{"mcpshka-open-ci-old", "mcpshka-open-ci-busy", "mcpshka-open-ci-new", "foreign"} {
		path := filepath.Join(base, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if name != "mcpshka-open-ci-new" {
			old := time.Now().Add(-25 * time.Hour)
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	old := filepath.Join(base, "mcpshka-open-ci-old")
	busy := filepath.Join(base, "mcpshka-open-ci-busy")
	f, err := os.Open(busy)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	plan := ReleaseCleanupPlan{}
	if err := planCIScratch(context.Background(), &plan, base, uint32(os.Geteuid())); err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) != 1 || plan.Items[0].Path != old || plan.Items[0].Action != "delete" {
		t.Fatalf("plan: %+v", plan.Items)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("dry-run changed target", err)
	}
	late, err := os.Open(old)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(late.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err != nil {
		late.Close()
		t.Fatal(err)
	}
	c := newCleaner(nil)
	err = c.removeReleaseCleanupItem(context.Background(), plan.Items[0])
	late.Close()
	if err == nil {
		t.Fatal("cleanup ignored lock taken after planning")
	}
	if err := c.removeReleaseCleanupItem(context.Background(), plan.Items[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old scratch remains: %v", err)
	}
	for _, name := range []string{"mcpshka-open-ci-busy", "mcpshka-open-ci-new", "foreign"} {
		if _, err := os.Stat(filepath.Join(base, name)); err != nil {
			t.Fatal(err)
		}
	}
}
