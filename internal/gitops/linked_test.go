package gitops

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"mcpshka/internal/policy"
)

// Audit 07.12 (A-1): main at V81, newer V83 work in a linked worktree.
func TestLinkedAheadFindsNewerWorktree(t *testing.T) {
	root := filepath.Join(t.TempDir(), "proj")
	os.MkdirAll(root, 0o755)
	run := func(dir string, args ...string) {
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run(root, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("v81"), 0o644)
	run(root, "add", "a.txt")
	run(root, "commit", "-qm", "V81")
	old := WorktreeRoot
	WorktreeRoot = filepath.Join(t.TempDir(), "wt")
	defer func() { WorktreeRoot = old }()
	os.MkdirAll(WorktreeRoot, 0o755)
	s := New(&policy.Policy{AllowedWorkdirs: []string{filepath.Dir(root), WorktreeRoot}, DeniedCommands: map[string]struct{}{}})
	v83, err := s.Worktree(WorktreeInput{Op: "create", Path: root, Branch: "dot/v83"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Worktree(WorktreeInput{Op: "create", Path: root, Branch: "dot/idle"}); err != nil {
		t.Fatal(err)
	}
	dir := v83.Worktree.Path
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("v83"), 0o644)
	run(dir, "commit", "-qam", "V83 export")
	list, err := s.Worktree(WorktreeInput{Op: "list", Path: root})
	if err != nil {
		t.Fatal(err)
	}
	got := s.LinkedAhead(root, list.Worktrees, 5)
	if len(got) != 1 || got[0].Path != dir || got[0].Ahead != 1 || got[0].Subject != "V83 export" || got[0].Branch == "" {
		t.Fatalf("linked: %+v", got)
	}
}
