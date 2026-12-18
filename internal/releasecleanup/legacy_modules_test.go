package releasecleanup

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyGoModulesPreviewAndApply(t *testing.T) {
	base := t.TempDir()
	paths := []string{filepath.Join(base, "go-mod"), filepath.Join(base, "gomod-lane"), filepath.Join(base, "shared")}
	for _, path := range paths {
		hidden := filepath.Join(path, ".hidden")
		if err := os.MkdirAll(hidden, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(hidden, "module"), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	proc := t.TempDir()
	ctx := context.Background()
	plan := ReleaseCleanupPlan{}
	if err := planLegacyModules(ctx, &plan, paths[:2], uint32(os.Geteuid()), proc); err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) != 2 || plan.Items[0].Bytes != 4 || plan.Items[1].Bytes != 4 ||
		plan.Items[0].Action != "delete" || plan.Items[1].Action != "delete" {
		t.Fatalf("legacy preview must include both hidden files: %+v", plan.Items)
	}
	pid := filepath.Join(proc, "42")
	if err := os.Mkdir(pid, 0700); err != nil {
		t.Fatal(err)
	}
	comm := filepath.Join(pid, "comm")
	if err := os.WriteFile(comm, []byte("go"), 0600); err != nil {
		t.Fatal(err)
	}
	c := newCleaner(nil)
	if err := c.removeReleaseCleanupItem(ctx, plan.Items[0]); err == nil {
		t.Fatal("active Go process must block cleanup")
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("preview or busy apply changed %s: %v", path, err)
		}
	}
	if _, err := os.Stat("/usr/bin/go"); os.IsNotExist(err) {
		t.Skip("H96 Go binary unavailable for apply check")
	}
	if err := os.Remove(comm); err != nil {
		t.Fatal(err)
	}
	for _, item := range plan.Items {
		if err := c.removeReleaseCleanupItem(ctx, item); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(item.Path); !os.IsNotExist(err) {
			t.Fatalf("legacy cache remains: %s: %v", item.Path, err)
		}
	}
	if _, err := os.Stat(paths[2]); err != nil {
		t.Fatalf("shared cache changed: %v", err)
	}
}
