package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"mcpshka/internal/policy"
)

func TestObserveTrackedCommit(t *testing.T) {
	root := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", root}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("Git fixture: %s %v", out, err)
		}
	}
	git("init", "-q")
	git("-c", "user.name=test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-qm", "baseline")
	before, err := CommitHEAD(root)
	if err != nil {
		t.Fatal(err)
	}
	marker := "mcpshka-0123456789abcdef0123456789abcdef"
	if _, absent, err := ObserveCommit(context.Background(), root, marker, before); err != nil || !absent {
		t.Fatal("unchanged ref was not observed", absent, err)
	}
	if err := os.WriteFile(filepath.Join(root, "input.txt"), []byte("tracked input"), 0600); err != nil {
		t.Fatal(err)
	}
	p := policy.Default()
	p.AllowedWorkdirs = []string{root}
	result, err := New(p).CommitTracked(root, []string{"input.txt"}, nil, "tracked action", nil, marker)
	if err != nil {
		t.Fatal(err)
	}
	recovered, absent, err := ObserveCommit(context.Background(), root, marker, before)
	if err != nil || absent || recovered.Commit != result.Commit || len(recovered.Files) != 1 || recovered.Files[0] != "input.txt" {
		t.Fatalf("wrong commit proof: %+v absent=%v err=%v", recovered, absent, err)
	}
	if found, absent, err := ObserveCommit(context.Background(), root, "mcpshka-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", before); err != nil || absent || found.Commit != "" {
		t.Fatal("foreign ref change attributed to another call", found, absent, err)
	}
}
