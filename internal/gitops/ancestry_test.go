package gitops

import (
	"os/exec"
	"strings"
	"testing"

	"mcpshka/internal/policy"
)

// MCP-299: only git's own answer is "not an ancestor" (exit 1, or a commit
// absent from the repository); other failures are errors the gate reports
// as UNKNOWN, never as a false history mismatch.
func TestIsAncestorAnswers(t *testing.T) {
	s, root := makeRepo(t)
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = root
		cmd.Env = policy.MinimalEnv(root)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	first := git("rev-parse", "HEAD")
	base := git("rev-parse", "--abbrev-ref", "HEAD")
	git("checkout", "-qb", "side")
	git("commit", "-q", "--allow-empty", "-m", "side")
	side := git("rev-parse", "HEAD")
	git("checkout", "-q", base)
	git("commit", "-q", "--allow-empty", "-m", "next")
	if ok, err := s.IsAncestor(root, first); err != nil || !ok {
		t.Fatalf("ancestor: %v %v", ok, err)
	}
	if ok, err := s.IsAncestor(root, side); err != nil || ok {
		t.Fatalf("side branch: %v %v", ok, err)
	}
	if ok, err := s.IsAncestor(root, strings.Repeat("ab", 20)); err != nil || ok {
		t.Fatalf("absent commit: %v %v", ok, err)
	}
}
