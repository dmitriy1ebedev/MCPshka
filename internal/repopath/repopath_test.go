package repopath

import "testing"

// The live worktree of this checkout names its repository; anything else is "".
func TestWorktree(t *testing.T) {
	if got := Worktree("/root/repos/wt/mcpshka-feat-0.12.6"); got != "" && got != "/root/repos/mcpshka" {
		t.Fatalf("worktree: %q", got)
	}
	for _, p := range []string{"/root/repos/mcpshka", "/root/repos/wt/../mcpshka", "/tmp/x", "/root/repos/wt/a/b"} {
		if got := Worktree(p); got != "" {
			t.Fatalf("%s: %q", p, got)
		}
	}
}
