// Package ciscratch coordinates lifetime and cleanup of open-core CI exports.
package ciscratch

import (
	"os"
	"syscall"
)

const (
	Root   = "/var/lib/mcpshka-ci-scratch"
	Prefix = "mcpshka-open-ci-"
)

// Lock pins the directory itself so activity does not depend on its mtime.
func Lock(path string, mode int) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
