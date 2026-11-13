package agents

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScopeArgs(t *testing.T) {
	if got, err := ScopeArgs("/root/repos/diag/"); err != nil || len(got) != 1 || got[0] != "/root/repos/diag" {
		t.Fatalf("repo: %v %v", got, err)
	}
	if _, err := ScopeArgs("/root/repos/wt/not-a-worktree-" + filepath.Base(t.TempDir())); err == nil {
		t.Fatal("a missing worktree must be refused")
	}
	// A live worktree of this checkout, when the test runs inside one.
	wd, _ := os.Getwd()
	root := filepath.Dir(filepath.Dir(wd))
	if got, err := ScopeArgs(root); err == nil && len(got) == 2 && got[1] != "/root/repos/mcpshka" {
		t.Fatalf("worktree: %v", got)
	}
}
