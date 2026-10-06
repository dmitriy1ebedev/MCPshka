package project

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"remoutka/internal/policy"
)

func TestDetectGoGitProject(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q", root)
	cmd.Env = policy.MinimalEnv(root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.test/remoutka\n\ngo 1.26\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p := &policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}}
	out, err := New(p).Detect(root)
	if err != nil {
		t.Fatal(err)
	}
	if !out.Git || out.Root != root || out.Description != "example.test/remoutka" {
		t.Fatalf("unexpected project: %+v", out)
	}
	foundGo := false
	for _, kind := range out.Kinds {
		if kind == "go" {
			foundGo = true
		}
	}
	if !foundGo {
		t.Fatalf("go project not detected: %+v", out)
	}
}
