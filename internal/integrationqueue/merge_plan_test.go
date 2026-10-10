package integrationqueue

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestMergePlanFastForwardAndDivergence(t *testing.T) {
	dir := t.TempDir()
	gitTest(t, dir, "init", "-b", "main")
	gitTest(t, dir, "config", "user.name", "Integration Test")
	gitTest(t, dir, "config", "user.email", "test@example.invalid")
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "add", "file")
	gitTest(t, dir, "commit", "-m", "base")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	gitTest(t, dir, "checkout", "-b", "feature")
	if err := os.WriteFile(file, []byte("feature"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "commit", "-am", "feature")
	candidate := gitTest(t, dir, "rev-parse", "HEAD")
	p, err := PlanMerge(context.Background(), dir, "main", candidate)
	if err != nil || !p.FastForward || p.TargetHead != base {
		t.Fatalf("unexpected fast-forward: %+v %v", p, err)
	}
	gitTest(t, dir, "checkout", "main")
	if err := os.WriteFile(filepath.Join(dir, "other"), []byte("main"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "add", "other")
	gitTest(t, dir, "commit", "-m", "main update")
	p, err = PlanMerge(context.Background(), dir, "main", candidate)
	if err != nil || !p.Diverged || p.FastForward {
		t.Fatalf("unexpected divergence: %+v %v", p, err)
	}
	if _, err = PlanMerge(context.Background(), dir, "../main", candidate); err == nil {
		t.Fatal("unsafe ref accepted")
	}
}

func TestMergePlanAlreadyMerged(t *testing.T) {
	dir := t.TempDir()
	gitTest(t, dir, "init", "-b", "main")
	gitTest(t, dir, "config", "user.name", "Integration Test")
	gitTest(t, dir, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("base"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "add", "file")
	gitTest(t, dir, "commit", "-m", "base")
	base := gitTest(t, dir, "rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	gitTest(t, dir, "commit", "-am", "new")
	plan, err := PlanMerge(context.Background(), dir, "main", base)
	if err != nil || !plan.AlreadyMerged || plan.FastForward || plan.Diverged {
		t.Fatalf("unexpected: %+v %v", plan, err)
	}
}
