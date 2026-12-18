package projectlease

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNothingToLose(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git required")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", "a")
	run("commit", "-qm", "1")
	if why := NothingToLose(dir); why != "" {
		t.Fatalf("clean merged tree kept: %s", why)
	}
	run("checkout", "-qb", "feature")
	_ = os.WriteFile(filepath.Join(dir, "a"), []byte("2"), 0o600)
	if why := NothingToLose(dir); why != "worktree has uncommitted changes" {
		t.Fatalf("dirty tree: %q", why)
	}
	run("commit", "-qam", "2")
	if why := NothingToLose(dir); why != "HEAD is not in main yet" {
		t.Fatalf("unmerged branch: %q", why)
	}
	// Only where /root/repos is visible (H96, root CI): an unprivileged CI
	// user cannot tell a removed worktree from an unreadable one.
	if _, err := os.Stat("/root/repos"); err == nil {
		if why := NothingToLose("/root/repos/definitely-gone-worktree-xyz"); why != "" {
			t.Fatalf("removed repo worktree kept: %q", why)
		}
	}
	if why := NothingToLose(filepath.Join(t.TempDir(), "gone")); why == "" {
		t.Fatal("an invisible path must not count as nothing to lose")
	}
}

func TestAutoReleasePreviousBootBeforeHeartbeatGrace(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("stale release is a root operator action")
	}
	s, root := heartbeatSQLiteService(t)
	if _, err := s.AcquireTracked(root, "previous-boot-owner", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	key := "leases/" + filepath.Base(s.leasePath(root))
	raw, err := s.database.Get(key)
	if err != nil {
		t.Fatal(err)
	}
	var r record
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	r.OwnerPID, r.OwnerStartTicks = 2147483000, 1
	r.OwnerBootID = "9a510dee-aa1a-471d-86d5-720f79d283ad"
	raw, err = json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.database.Put(key, raw); err != nil {
		t.Fatal(err)
	}
	out := s.AutoReleaseStale(time.Now(), func(string) string { return "" })
	if len(out.Released) != 1 || out.Released[0] != root {
		t.Fatalf("previous-boot lease was kept: %+v", out)
	}
}

func TestAutoReleaseNotesEmptyStore(t *testing.T) {
	var s *Service
	if notes := s.AutoReleaseNotes(time.Now()); len(notes) != 0 {
		t.Fatalf("nil service released: %v", notes)
	}
}

// MCP-314: a dead chat's uncommitted work keeps its lease only for
// AutoStaleKeepWorkAfter; then the lease goes and the work stays in place.
func TestAutoReleaseDeadHolderLeavesWorkAfterKeepPeriod(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("stale release is a root operator action")
	}
	s, root := heartbeatSQLiteService(t)
	if _, err := s.AcquireTracked(root, "chat-apple-health", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	dirty := func(string) string { return reasonDirty }
	early := s.AutoReleaseStale(time.Now().Add(RemoteHolderQuiet+time.Hour), dirty)
	if len(early.Released) != 0 || early.Kept[root] != reasonDirty {
		t.Fatal("dirty lease of a recently dead holder released", early)
	}
	if other := s.AutoReleaseStale(time.Now().Add(AutoStaleKeepWorkAfter+time.Hour), func(string) string { return "worktree status unreadable" }); len(other.Released) != 0 {
		t.Fatal("unreadable tree released", other)
	}
	late := s.AutoReleaseStale(time.Now().Add(AutoStaleKeepWorkAfter+time.Hour), dirty)
	if len(late.Released) != 1 || late.Released[0] != root || !strings.Contains(late.WorkLeft[root], "left in place") {
		t.Fatal("dead holder kept the lease past the keep period", late)
	}
	if st, _ := s.Status(root); st.Held {
		t.Fatal("lease still held")
	}
}
