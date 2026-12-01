package workbenchruntime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"mcpshka/internal/failure"
)

func TestDirtyTreeIsTypedNoEffect(t *testing.T) {
	err := dirtyTree("/root/repos/lane", nil)
	d := failure.Details(err)
	if !failure.IsNoEffect(err) || d == nil || d.Code != "WORKTREE_DIRTY" || d.NextSafeAction.Tool != "project_commit" {
		t.Fatalf("dirty tree must be a typed no-effect refusal: %#v", d)
	}
}

// MCP-315: preserved untracked work of another chat does not block a sealed
// run of a committed candidate; a tracked change still does.
func TestTrackedDirtyIgnoresUntrackedWork(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required")
	}
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	git("init", "-q")
	_ = os.WriteFile(filepath.Join(dir, "a"), []byte("1"), 0o600)
	git("add", "a")
	git("commit", "-qm", "1")
	_ = os.WriteFile(filepath.Join(dir, "build_v37.py"), []byte("x"), 0o600)
	if d, err := trackedDirty(context.Background(), dir); err != nil || d != "" {
		t.Fatalf("untracked work blocked the run: %q %v", d, err)
	}
	_ = os.WriteFile(filepath.Join(dir, "a"), []byte("2"), 0o600)
	if d, err := trackedDirty(context.Background(), dir); err != nil || d == "" {
		t.Fatalf("tracked change not seen: %q %v", d, err)
	}
}
