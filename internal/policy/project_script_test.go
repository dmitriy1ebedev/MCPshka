package policy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProjectScriptsUseTheWorkdirProfile(t *testing.T) {
	root := t.TempDir()
	project := filepath.Join(root, "health")
	if err := os.MkdirAll(filepath.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(project, "private", "v52")
	plain := filepath.Join(root, "plain")
	for _, d := range []string{sub, plain} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	p := Default()
	p.AllowedWorkdirs = append(p.AllowedWorkdirs, root)
	for _, dir := range []string{project, sub, plain} {
		d, err := p.DecideCommandForWorkdir("python3", []string{"build_v65.py"}, dir)
		if err != nil || !d.Allowed || d.Class != ClassMutating {
			t.Fatalf("python3 in %s: %+v %v", dir, d, err)
		}
	}
	if d, err := p.DecideCommandForWorkdir("systemctl", []string{"restart", "x"}, project); err == nil || d.Allowed {
		t.Fatalf("privileged command inside a project must stay refused: %+v", d)
	}
}
