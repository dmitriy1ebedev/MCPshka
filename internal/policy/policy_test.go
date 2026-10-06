package policy

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWorkdirContainmentAndSymlinkEscape(t *testing.T) {
	root := t.TempDir()
	inside := filepath.Join(root, "project")
	if err := os.Mkdir(inside, 0700); err != nil {
		t.Fatal(err)
	}
	p := &Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}}

	got, err := p.CheckWorkdir(inside)
	if err != nil {
		t.Fatal(err)
	}
	if got != inside {
		t.Fatalf("got %q want %q", got, inside)
	}

	link := filepath.Join(root, "escape")
	if err := os.Symlink("/", link); err != nil {
		t.Fatal(err)
	}
	if _, err := p.CheckWorkdir(link); err == nil {
		t.Fatal("expected symlink escape to be rejected")
	}
}

func TestDefaultDeniedCommand(t *testing.T) {
	p := Default()
	for _, cmd := range []string{"reboot", "/usr/sbin/reboot", "mkfs.ext4"} {
		if err := p.CheckCommand(cmd); err == nil {
			t.Fatalf("expected %q to be denied", cmd)
		}
	}
}
