package projectlease

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// R2: the owner's forced reset against a live holder keeps the work in
// rescue/<lease> and tells the old holder why its lease is gone.
func TestForceRevokeRescuesWorkAndNamesRevocation(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("forced revocation is a root operator action")
	}
	s, root := heartbeatSQLiteService(t)
	git := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", root, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("one\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	git("commit", "-q", "-m", "base")
	held, err := s.AcquireTracked(root, "live-chat", strings.Repeat("d", 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := s.ForceRevoke(root, "owner", time.Now())
	if err != nil || r.RescueBranch == "" || r.Owner != "live-chat" {
		t.Fatal(r, err)
	}
	if got := git("show", r.RescueBranch+":new.txt"); got != "draft" {
		t.Fatal("untracked work not rescued:", got)
	}
	if got := git("show", r.RescueBranch+":a.txt"); got != "two" {
		t.Fatal("tracked change not rescued:", got)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "a.txt")); string(b) != "two\n" {
		t.Fatal("worktree touched")
	}
	if st, _ := s.Status(root); st.Held {
		t.Fatal("lease still held")
	}
	if _, err := s.ValidateHolder(root, held.Token); err == nil || !strings.Contains(err.Error(), "LEASE_REVOKED_BY_OWNER") || !strings.Contains(err.Error(), r.RescueBranch) {
		t.Fatal("old holder not told:", err)
	}
	if _, err := s.HeartbeatRefresh(root, held.Token); err == nil || !strings.Contains(err.Error(), "LEASE_REVOKED_BY_OWNER") {
		t.Fatal("heartbeat not told:", err)
	}
}
