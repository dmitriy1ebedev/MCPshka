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

func TestForceResetPinToleratesOnlyHeartbeat(t *testing.T) {
	original := record{LeaseID: "a", Owner: "chat", Token: "token", Generation: 2}
	current := original
	current.HeartbeatAt = time.Now()
	raw, err := json.Marshal(current)
	if err != nil || !sameLeaseExceptHeartbeat(raw, original) {
		t.Fatal("the same live holder refreshed its heartbeat", err)
	}
	current.Generation++
	raw, err = json.Marshal(current)
	if err != nil || sameLeaseExceptHeartbeat(raw, original) {
		t.Fatal("a new generation matched the revoked holder", err)
	}
}

// R2: the owner's forced reset against a live holder keeps the work in
// rescue/<lease> and tells the old holder why its lease is gone.
func TestForceRevokeRescuesWorkAndNamesRevocation(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("forced revocation is a root operator action")
	}
	s, root := heartbeatSQLiteService(t)
	inspect := recoveryProcessHolders
	t.Cleanup(func() { recoveryProcessHolders = inspect })
	recoveryProcessHolders = func(string) ([]ProcessHolder, error) {
		return []ProcessHolder{{}}, nil
	}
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
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("staged\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("two\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "new.txt"), []byte("draft\n"), 0600); err != nil {
		t.Fatal(err)
	}
	plan := ForceResetPlan{Path: root, LeaseID: held.Status.LeaseID, Generation: held.Status.Generation, GitCommonDir: held.Status.CommonGitDir}
	bad := plan
	bad.Generation++
	if _, err := s.ForceRevoke(bad, "owner", time.Now()); err == nil {
		t.Fatal("force reset accepted a changed lease generation")
	}
	if _, err := s.ForceRevoke(plan, "owner", time.Now()); err == nil {
		t.Fatal("force reset accepted a live local writer")
	}
	if st, _ := s.Status(root); !st.Held || git("branch", "--list", "rescue/*") != "" {
		t.Fatal("refusal changed the lease or created a rescue branch")
	}
	recoveryProcessHolders = func(string) ([]ProcessHolder, error) { return nil, nil }
	r, err := s.ForceRevoke(plan, "owner", time.Now())
	if err != nil || r.RescueBranch == "" || r.Owner != "live-chat" {
		t.Fatal(r, err)
	}
	if got := git("show", r.RescueBranch+":new.txt"); got != "draft" {
		t.Fatal("untracked work not rescued:", got)
	}
	if got := git("show", r.RescueBranch+":a.txt"); got != "two" {
		t.Fatal("tracked change not rescued:", got)
	}
	if got := git("show", r.RescueBranch+"^:a.txt"); got != "staged" || git("show", ":a.txt") != "staged" {
		t.Fatal("staged work lost or index changed:", got)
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

	held, err = s.AcquireTracked(root, "idle-chat", strings.Repeat("e", 32))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(RemoteHolderQuiet + time.Minute)
	stale, err := s.PreviewStaleRelease(root, now)
	if err != nil {
		t.Fatal(err)
	}
	r, err = s.RevokeStaleByOwner(stale, "owner", now)
	if err != nil || r.RescueBranch == "" || r.ReasonCode != "LEASE_REVOKED_BY_OWNER" {
		t.Fatal(r, err)
	}
	if got := git("show", r.RescueBranch+":a.txt"); got != "two" {
		t.Fatal("stale owner reset lost the worktree change:", got)
	}
	if _, err := s.ValidateHolder(root, held.Token); err == nil || !strings.Contains(err.Error(), r.RescueBranch) {
		t.Fatal("stale holder not told:", err)
	}
}
