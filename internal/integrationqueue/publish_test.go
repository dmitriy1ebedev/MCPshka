package integrationqueue

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func publishFixture(t *testing.T) (repo, base, candidate string, git func(...string) string) {
	t.Helper()
	repo = t.TempDir()
	git = func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "-b", "main")
	git("config", "user.name", "Publish Test")
	git("config", "user.email", "publish@example.invalid")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a"), 0644); err != nil {
		t.Fatal(err)
	}
	git("add", "a.txt")
	git("commit", "-m", "base")
	base = git("rev-parse", "HEAD")
	git("checkout", "-b", "feature")
	if err := os.WriteFile(filepath.Join(repo, "b.txt"), []byte("b"), 0644); err != nil {
		t.Fatal(err)
	}
	git("add", "b.txt")
	git("commit", "-m", "candidate")
	candidate = git("rev-parse", "HEAD")
	git("checkout", "main")
	return repo, base, candidate, git
}

func TestPublishFastForwardsOnlyFromAdmittedTarget(t *testing.T) {
	repo, base, candidate, git := publishFixture(t)
	if err := os.WriteFile(filepath.Join(repo, "ROADMAP.md"), []byte("local untracked"), 0644); err != nil {
		t.Fatal(err)
	}
	state, err := PublishFastForward(context.Background(), repo, "main", base, candidate)
	if err != nil || state != "PUBLISHED" || git("rev-parse", "HEAD") != candidate {
		t.Fatal("publication failed", state, err)
	}
	if _, err := os.Stat(filepath.Join(repo, "b.txt")); err != nil {
		t.Fatal("working tree not updated", err)
	}
	if state, err := PublishFastForward(context.Background(), repo, "main", base, candidate); err != nil || state != "ALREADY_PUBLISHED" {
		t.Fatal("repeat must be a no-op", state, err)
	}
}

func TestPublishHoldsOnDirtyMovedOrDivergedTarget(t *testing.T) {
	repo, base, candidate, git := publishFixture(t)
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("dirty"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := PublishFastForward(context.Background(), repo, "main", base, candidate); err == nil {
		t.Fatal("dirty tracked checkout published")
	}
	git("checkout", "--", "a.txt")
	if err := os.WriteFile(filepath.Join(repo, "c.txt"), []byte("c"), 0644); err != nil {
		t.Fatal(err)
	}
	git("add", "c.txt")
	git("commit", "-m", "someone else on main")
	if _, err := PublishFastForward(context.Background(), repo, "main", base, candidate); err == nil || git("rev-parse", "HEAD") == candidate {
		t.Fatal("moved target fast-forwarded")
	}
	moved := git("rev-parse", "HEAD")
	if _, err := PublishFastForward(context.Background(), repo, "main", moved, candidate); err == nil {
		t.Fatal("diverged candidate published")
	}
	git("checkout", "feature")
	if _, err := PublishFastForward(context.Background(), repo, "main", moved, candidate); err == nil {
		t.Fatal("published while checkout is on another branch")
	}
}

func TestPublishNamesFreshIndexLockAndClearsAbandonedOne(t *testing.T) {
	repo, base, candidate, git := publishFixture(t)
	lock := filepath.Join(repo, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	_, err := PublishFastForward(context.Background(), repo, "main", base, candidate)
	if err == nil || !strings.Contains(err.Error(), "index is locked") || git("rev-parse", "HEAD") != base {
		t.Fatal("fresh lock must hold with its reason", err)
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal("fresh lock must not be removed", err)
	}
	old := time.Now().Add(-staleIndexLockAge - time.Minute)
	if err := os.Chtimes(lock, old, old); err != nil {
		t.Fatal(err)
	}
	state, err := PublishFastForward(context.Background(), repo, "main", base, candidate)
	if err != nil || state != "PUBLISHED_STALE_LOCK_CLEARED" || git("rev-parse", "HEAD") != candidate {
		t.Fatal("abandoned lock blocked publication", state, err)
	}
}
