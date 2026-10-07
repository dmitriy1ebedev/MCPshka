package policy

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestExtendEnv(t *testing.T) {
	base := []string{"PATH=/bin", "HOME=/tmp"}
	got, err := ExtendEnv(base, map[string]string{"Z_TEST": "ok", "A_TEST": "value=2"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"PATH=/bin", "HOME=/tmp", "A_TEST=value=2", "Z_TEST=ok"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
	if len(base) != 2 {
		t.Fatal("mutated baseline")
	}
	for _, additions := range []map[string]string{
		{"PATH": "/unsafe"}, {"9BAD": "x"}, {"BAD=NAME": "x"},
		{"GOOD": "line\nfeed"}, {"GOOD": "nul\x00byte"},
	} {
		if _, err := ExtendEnv(base, additions); err == nil {
			t.Fatalf("accepted %q", additions)
		}
	}
	if _, err := ExtendEnv([]string{"BROKEN"}, nil); err == nil {
		t.Fatal("accepted invalid baseline")
	}
}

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

func TestDefaultCommandClassesAndEnforcement(t *testing.T) {
	p := Default()
	tests := []struct {
		name    string
		command string
		args    []string
		class   CommandClass
		allowed bool
	}{
		{name: "ls", command: "ls", class: ClassReadOnly, allowed: true},
		{name: "git status", command: "git", args: []string{"status", "--short"}, class: ClassReadOnly, allowed: true},
		{name: "git commit", command: "git", args: []string{"commit", "-m", "x"}, class: ClassMutating, allowed: true},
		{name: "git hard reset", command: "git", args: []string{"reset", "--hard", "HEAD"}, class: ClassDestructive, allowed: false},
		{name: "rm", command: "/bin/rm", args: []string{"-rf", "x"}, class: ClassDestructive, allowed: false},
		{name: "sudo", command: "sudo", args: []string{"id"}, class: ClassPrivileged, allowed: false},
		{name: "systemctl status", command: "systemctl", args: []string{"status", "ssh"}, class: ClassReadOnly, allowed: true},
		{name: "systemctl restart", command: "systemctl", args: []string{"restart", "ssh"}, class: ClassPrivileged, allowed: false},
		{name: "unknown executable", command: "my-project-tool", class: ClassMutating, allowed: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := p.ClassifyCommand(tt.command, tt.args); got != tt.class {
				t.Fatalf("class=%q want=%q", got, tt.class)
			}
			decision, err := p.DecideCommand(tt.command, tt.args)
			if decision.Class != tt.class || decision.Allowed != tt.allowed {
				t.Fatalf("decision=%+v want class=%q allowed=%v", decision, tt.class, tt.allowed)
			}
			if tt.allowed && err != nil {
				t.Fatalf("allowed command rejected: %v", err)
			}
			if !tt.allowed && err == nil {
				t.Fatal("disallowed command accepted")
			}
		})
	}
}

func TestLegacyCustomPolicyWithoutClassMapDoesNotImplicitlyDeny(t *testing.T) {
	p := &Policy{DeniedCommands: map[string]struct{}{}}
	decision, err := p.DecideCommand("rm", []string{"file"})
	if err != nil {
		t.Fatalf("legacy custom policy rejected command: %v", err)
	}
	if !decision.Allowed || decision.Class != ClassDestructive {
		t.Fatalf("unexpected decision: %+v", decision)
	}
}
