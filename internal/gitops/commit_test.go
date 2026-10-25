package gitops

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/policy"
)

func TestCommitOnlyListedFiles(t *testing.T) {
	root := t.TempDir()
	run := func(args ...string) string {
		c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		c.Dir = root
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
		return string(out)
	}
	run("init", "-q")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("a"), 0o644)
	run("add", "a.txt")
	run("commit", "-qm", "seed")
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("a2"), 0o644)
	os.WriteFile(filepath.Join(root, "b.txt"), []byte("b"), 0o644)
	run("add", "b.txt") // staged but not listed: must stay out
	s := New(&policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}})
	res, err := s.Commit(root, []string{"a.txt"}, "update a")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Commit) != 40 || !strings.Contains(res.Stat, "a.txt") || strings.Contains(res.Stat, "b.txt") {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(run("status", "--porcelain"), "b.txt") {
		t.Fatal("unlisted staged file was committed")
	}
	if _, err := s.Commit(root, []string{"../x"}, "m"); err == nil {
		t.Fatal("path outside the repo accepted")
	}
	if _, err := s.Commit(root, []string{"a.txt"}, "again"); err == nil {
		t.Fatal("commit without changes accepted")
	}
}
