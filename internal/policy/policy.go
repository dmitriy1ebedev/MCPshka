package policy

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Policy struct {
	AllowedWorkdirs []string
	DeniedCommands  map[string]struct{}
}

func Default() *Policy {
	return &Policy{
		AllowedWorkdirs: []string{"/root/repos", "/var/lib/chatops", "/tmp"},
		DeniedCommands: map[string]struct{}{
			"shutdown": {}, "reboot": {}, "poweroff": {}, "halt": {},
			"mkfs": {}, "mkfs.ext4": {}, "fdisk": {}, "parted": {},
		},
	}
}

func (p *Policy) CheckCommand(command string) error {
	if command == "" {
		return errors.New("command is empty")
	}
	base := filepath.Base(command)
	if _, denied := p.DeniedCommands[base]; denied {
		return fmt.Errorf("command %q is denied by policy", base)
	}
	return nil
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

func MinimalEnv(home string) []string {
	if home == "" {
		home = "/var/lib/remoutka/home"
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
