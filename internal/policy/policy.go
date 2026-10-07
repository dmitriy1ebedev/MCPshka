package policy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type CommandClass string

const (
	ClassReadOnly    CommandClass = "read_only"
	ClassMutating    CommandClass = "mutating"
	ClassDestructive CommandClass = "destructive"
	ClassPrivileged  CommandClass = "privileged"
)

type CommandDecision struct {
	Class   CommandClass "json:\"class\""
	Allowed bool         "json:\"allowed\""
	Reason  string       "json:\"reason,omitempty\""
}

type Policy struct {
	AllowedWorkdirs       []string
	DeniedCommands        map[string]struct{}
	AllowedCommandClasses map[CommandClass]bool
}

func Default() *Policy {
	return &Policy{
		AllowedWorkdirs: []string{"/root/repos", "/var/lib/chatops", "/tmp"},
		DeniedCommands: map[string]struct{}{
			"shutdown": {}, "reboot": {}, "poweroff": {}, "halt": {},
			"mkfs": {}, "mkfs.ext4": {}, "fdisk": {}, "parted": {},
		},
		AllowedCommandClasses: map[CommandClass]bool{
			ClassReadOnly: true,
			ClassMutating: true,
		},
	}
}

func (p *Policy) CheckCommand(command string, args ...string) error {
	_, err := p.DecideCommand(command, args)
	return err
}

func (p *Policy) DecideCommand(command string, args []string) (CommandDecision, error) {
	if command == "" {
		return CommandDecision{}, errors.New("command is empty")
	}
	base := filepath.Base(command)
	class := p.ClassifyCommand(command, args)
	decision := CommandDecision{Class: class, Allowed: true}

	if _, denied := p.DeniedCommands[base]; denied {
		decision.Allowed = false
		decision.Reason = "explicit denylist"
		return decision, fmt.Errorf("command %q class %s is denied by policy", base, class)
	}
	if len(p.AllowedCommandClasses) > 0 && !p.AllowedCommandClasses[class] {
		decision.Allowed = false
		decision.Reason = "command class is not enabled"
		return decision, fmt.Errorf("command %q class %s is not allowed by policy", base, class)
	}
	return decision, nil
}

func (p *Policy) ClassifyCommand(command string, args []string) CommandClass {
	base := strings.ToLower(filepath.Base(command))

	if strings.HasPrefix(base, "mkfs.") {
		return ClassDestructive
	}

	switch base {
	case "ls", "cat", "pwd", "grep", "rg", "find", "stat", "head", "tail",
		"wc", "file", "uname", "id", "whoami", "ps", "pgrep", "free", "df",
		"du", "date", "readlink", "realpath", "which", "type", "printf", "echo",
		"journalctl":
		return ClassReadOnly

	case "rm", "rmdir", "shred", "truncate", "dd", "wipefs", "fdisk", "parted",
		"reboot", "shutdown", "poweroff", "halt", "kill", "pkill", "killall":
		return ClassDestructive

	case "sudo", "su", "doas", "pkexec", "mount", "umount", "chown", "chgrp",
		"iptables", "ip6tables", "nft", "sysctl", "service", "apt", "apt-get",
		"dpkg", "dnf", "yum", "pacman", "docker", "podman":
		return ClassPrivileged

	case "systemctl":
		if len(args) > 0 {
			switch args[0] {
			case "status", "show", "is-active", "is-enabled", "list-units", "list-unit-files":
				return ClassReadOnly
			}
		}
		return ClassPrivileged

	case "git":
		if len(args) > 0 {
			switch args[0] {
			case "status", "diff", "log", "show", "rev-parse", "ls-files", "ls-tree",
				"describe", "shortlog", "blame":
				return ClassReadOnly
			case "clean":
				return ClassDestructive
			case "reset":
				for _, arg := range args[1:] {
					if arg == "--hard" {
						return ClassDestructive
					}
				}
			}
		}
		return ClassMutating
	}

	// Unknown executables are conservatively treated as mutating. This is risk
	// routing, not a sandbox: interpreters and build tools can execute arbitrary code.
	return ClassMutating
}

func (p *Policy) CheckWorkdir(dir string) (string, error) {
	if dir == "" {
		dir = "/root/repos"
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve workdir: %w", err)
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("workdir is not a directory: %s", real)
	}
	for _, root := range p.AllowedWorkdirs {
		rootReal, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(rootReal, real)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return real, nil
		}
	}
	return "", fmt.Errorf("workdir %q is outside allowed roots", real)
}

// ExtendEnv adds explicitly approved variables without inheriting the daemon's
// environment. Invalid names and attempts to override the fixed baseline fail closed.
func ExtendEnv(base []string, additions map[string]string) ([]string, error) {
	out := append([]string(nil), base...)
	seen := make(map[string]bool, len(base)+len(additions))
	for _, entry := range base {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || !validEnvName(key) || seen[key] {
			return nil, fmt.Errorf("invalid baseline environment")
		}
		seen[key] = true
	}
	keys := make([]string, 0, len(additions))
	for key, value := range additions {
		if !validEnvName(key) || strings.ContainsAny(value, "\x00\n\r") || seen[key] {
			return nil, fmt.Errorf("invalid or reserved environment variable %q", key)
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		out = append(out, key+"="+additions[key])
	}
	return out, nil
}

func validEnvName(key string) bool {
	if key == "" {
		return false
	}
	for i, r := range key {
		if !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || r == '_' || (i > 0 && r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

func MinimalEnv(home string) []string {
	if home == "" {
		home = "/var/lib/mcpshka/home"
	}
	cache := filepath.Join(home, ".cache")
	return []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"HOME=" + home,
		"XDG_CACHE_HOME=" + cache,
		"GOCACHE=" + filepath.Join(cache, "go-build"),
		"GOMODCACHE=" + filepath.Join(cache, "go-mod"),
		"GOPATH=" + filepath.Join(home, "go"),
		"NPM_CONFIG_CACHE=" + filepath.Join(cache, "npm"),
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"TERM=dumb",
	}
}

func (p *Policy) ResolveExisting(path string) (string, error) {
	if path == "" {
		return "", errors.New("path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("resolve path: %w", err)
	}
	if !p.withinAllowedRoot(real) {
		return "", fmt.Errorf("path %q is outside allowed roots", real)
	}
	return real, nil
}

func (p *Policy) ResolveForWrite(path string) (string, error) {
	if path == "" {
		return "", errors.New("path is empty")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if _, err := os.Lstat(abs); err == nil {
		return p.ResolveExisting(abs)
	} else if !os.IsNotExist(err) {
		return "", err
	}
	parent := filepath.Dir(abs)
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return "", fmt.Errorf("resolve parent: %w", err)
	}
	if !p.withinAllowedRoot(realParent) {
		return "", fmt.Errorf("path %q is outside allowed roots", abs)
	}
	return filepath.Join(realParent, filepath.Base(abs)), nil
}

func (p *Policy) withinAllowedRoot(path string) bool {
	for _, root := range p.AllowedWorkdirs {
		rootReal, err := filepath.EvalSymlinks(root)
		if err != nil {
			continue
		}
		rel, err := filepath.Rel(rootReal, path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
