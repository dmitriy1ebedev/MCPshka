package projectlease

import (
	"encoding/json"
	"mcpshka/internal/policy"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStaleReleaseOnlyForGoneHolders(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("stale release is a root operator action")
	}
	s, root := heartbeatSQLiteService(t)
	if _, err := s.AcquireTracked(root, "dead-chat", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewStaleRelease(root, time.Now()); err == nil || !strings.Contains(err.Error(), "holder may be alive") {
		t.Fatal("fresh lease offered for release", err)
	}
	later := time.Now().Add(3 * time.Hour)
	p, err := s.PreviewStaleRelease(root, later)
	if err != nil || p.Owner != "dead-chat" || p.RecordSHA256 == "" {
		t.Fatal("stale lease not planned", p, err)
	}
	tampered := p
	tampered.RecordSHA256 = strings.Repeat("0", 64)
	if _, err := s.ReleaseStale(tampered, later); err == nil {
		t.Fatal("changed record released")
	}
	out, err := s.ReleaseStale(p, later)
	if err != nil || !out.Released {
		t.Fatal("stale lease not released", out, err)
	}
	if st, _ := s.Status(root); st.Held {
		t.Fatal("lease still held")
	}
	if _, err := s.ReleaseStale(p, later); err == nil {
		t.Fatal("release replayed on an absent lease")
	}
}

func TestStaleAfterRebootUsesGraceSinceBoot(t *testing.T) {
	boot := time.Date(2026, 10, 22, 17, 15, 0, 0, time.UTC)
	old := hostBootTime
	hostBootTime = func() time.Time { return boot }
	t.Cleanup(func() { hostBootTime = old })
	beforeBoot := boot.Add(-10 * time.Minute)
	if silent, limit := staleSince(beforeBoot, boot.Add(5*time.Minute)); limit != RebootGrace || silent >= limit {
		t.Fatal("pre-boot heartbeat stale before the grace passed", silent, limit)
	}
	if silent, limit := staleSince(beforeBoot, boot.Add(RebootGrace+time.Minute)); silent < limit {
		t.Fatal("pre-boot heartbeat still held after the grace", silent, limit)
	}
	afterBoot := boot.Add(time.Minute)
	if silent, limit := staleSince(afterBoot, afterBoot.Add(time.Hour)); limit != StaleLeaseAge || silent >= limit {
		t.Fatal("post-boot heartbeat lost the 2 h rule", silent, limit)
	}
	hostBootTime = func() time.Time { return time.Time{} }
	if _, limit := staleSince(beforeBoot, boot.Add(time.Hour)); limit != StaleLeaseAge {
		t.Fatal("unknown boot time must keep the 2 h rule")
	}
}

func TestStaleReleaseForEndedAgentTask(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("stale release is a root operator action")
	}
	s, root := heartbeatSQLiteService(t)
	if _, err := s.AcquireTracked(root, "codex-diag", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	defer func(f func(string, time.Time, time.Time) bool) { endedAgentHolder = f }(endedAgentHolder)
	endedAgentHolder = func(string, time.Time, time.Time) bool { return false }
	if _, err := s.PreviewStaleRelease(root, time.Now()); err == nil {
		t.Fatal("fresh lease of a possibly live holder offered")
	}
	endedAgentHolder = func(r string, _, _ time.Time) bool { return r == root }
	if p, err := s.PreviewStaleRelease(root, time.Now()); err != nil || p.Owner != "codex-diag" {
		t.Fatal("ended agent task lease not planned", p, err)
	}
}

func TestStaleReleaseNestedOrphan(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root operator required")
	}
	s, base := heartbeatSQLiteService(t)
	root := filepath.Join(base, "repo", "bin", "old-worktree")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcquireTracked(root, "dead-nested", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(root)); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(3 * time.Hour)
	p, err := s.PreviewStaleRelease(root, later)
	if err != nil || p.Path != root {
		t.Fatal("orphan not planned at exact path", p, err)
	}
	if out, err := s.ReleaseStale(p, later); err != nil || !out.Released {
		t.Fatal("orphan not released", out, err)
	}
	if _, err := s.database.Get("leases/" + filepath.Base(s.leasePath(root))); err == nil {
		t.Fatal("orphan record remains")
	}
}

func TestStaleReleaseRejectsPathAliasesAndForeignRecord(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root operator required")
	}
	s, base := heartbeatSQLiteService(t)
	root := filepath.Join(base, "repo", "bin", "worktree")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcquireTracked(root, "dead", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(filepath.Join(base, "repo"), alias); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(3 * time.Hour)
	for _, path := range []string{filepath.Join(alias, "bin", "worktree"), root + "/../worktree", "/outside/repos/absent"} {
		if _, err := s.PreviewStaleRelease(path, later); err == nil {
			t.Fatalf("unsafe scope accepted: %s", path)
		}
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
	r.ProjectRoot = filepath.Join(base, "repo")
	changed, _ := json.Marshal(r)
	if err := s.database.Put(key, changed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewStaleRelease(root, later); err == nil {
		t.Fatal("foreign record accepted")
	}
}

func TestStaleReleaseRejectsLiveOwnerAndDeletedDirectoryHolder(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root operator required")
	}
	s, base := heartbeatSQLiteService(t)
	root := filepath.Join(base, "repo", "worktree")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcquireTracked(root, "owner", strings.Repeat("c", 32)); err != nil {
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
	r.OwnerPID = os.Getpid()
	changed, _ := json.Marshal(r)
	if err := s.database.Put(key, changed); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(3 * time.Hour)
	if _, err := s.PreviewStaleRelease(root, later); err == nil || !strings.Contains(err.Error(), "owner process") {
		t.Fatal("live owner accepted", err)
	}
	if err := s.database.Put(key, raw); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewStaleRelease(root, later); err == nil || !strings.Contains(err.Error(), "live processes") {
		t.Fatal("deleted directory holder accepted", err)
	}
}

func TestStaleReleasePathRejectsEverySymlinkLevel(t *testing.T) {
	base := t.TempDir()
	s := &Service{policy: &policy.Policy{AllowedWorkdirs: []string{base}}}
	root := filepath.Join(base, "repo", "bin", "worktree")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := s.staleReleasePath(root); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(base, "repo"), filepath.Join(base, "repo", "bin"), root} {
		moved := path + "-real"
		if err := os.Rename(path, moved); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(moved, path); err != nil {
			t.Fatal(err)
		}
		if err := s.staleReleasePath(root); err == nil {
			t.Fatalf("symlink at %s accepted", path)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(moved, path); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(base, "absent"), root); err != nil {
		t.Fatal(err)
	}
	if err := s.staleReleasePath(root); err == nil {
		t.Fatal("dangling alias treated as orphan")
	}
	for _, path := range []string{root + "/../worktree", base + "/" + strings.Repeat("nested/", 33) + "gone", filepath.Join(filepath.Dir(base), "foreign")} {
		if err := s.staleReleasePath(path); err == nil {
			t.Fatalf("unsafe path accepted: %s", path)
		}
	}
}

func TestStaleReleaseDoesNotResolveParentRepositoryLease(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root operator required")
	}
	s, base := heartbeatSQLiteService(t)
	parent := filepath.Join(base, "repo")
	root := filepath.Join(parent, "bin", "worktree")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcquireTracked(parent, "parent-owner", strings.Repeat("a", 32)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcquireTracked(root, "nested-owner", strings.Repeat("b", 32)); err != nil {
		t.Fatal(err)
	}
	// The parent becoming a repository must not redirect the nested lease key.
	if out, err := exec.Command("git", "init", "--quiet", parent).CombinedOutput(); err != nil {
		t.Fatalf("git init: %s: %v", out, err)
	}
	later := time.Now().Add(3 * time.Hour)
	p, err := s.PreviewStaleRelease(root, later)
	if err != nil || p.Path != root || p.Owner != "nested-owner" {
		t.Fatal("nested scope redirected", p, err)
	}
	if out, err := s.ReleaseStale(p, later); err != nil || !out.Released {
		t.Fatal(out, err)
	}
	if st, err := s.Status(parent); err != nil || !st.Held || st.Owner != "parent-owner" {
		t.Fatal("parent lease affected", st, err)
	}
}

func TestStaleReleaseRejectsDeletedReadOnlyFileHolder(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("root operator required")
	}
	s, base := heartbeatSQLiteService(t)
	root := filepath.Join(base, "repo", "worktree")
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AcquireTracked(root, "dead", strings.Repeat("c", 32)); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(root, "held")
	if err := os.WriteFile(name, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	held, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PreviewStaleRelease(root, time.Now().Add(3*time.Hour)); err == nil || !strings.Contains(err.Error(), "live processes") {
		t.Fatal("unsealed deleted handle ignored", err)
	}
}
