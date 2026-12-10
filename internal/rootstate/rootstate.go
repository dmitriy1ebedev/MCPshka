// Package rootstate writes the broker's root-only JSON state files: 0600,
// no symlinks, one link, fsync of the file and its directory. Callers keep
// the policy (which file, who may write it); this is only the mechanics.
package rootstate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
)

// MaxRecord bounds one record written by WriteJSON.
const MaxRecord = 65536

// MaxLocked bounds a state file opened by OpenLocked (ledgers, permits).
const MaxLocked = 4096

// ErrTooLarge: the record does not fit MaxRecord.
var ErrTooLarge = errors.New("root state record too large")

// ErrUnsafe: the file is not a private regular root file with one link.
var ErrUnsafe = errors.New("unsafe root state file")

// WriteJSON stores obj at path. exclusive creates the file and fails when it
// exists (one-shot permits, grants); otherwise it is replaced atomically.
func WriteJSON(path string, obj any, exclusive bool) error {
	raw, err := json.Marshal(obj)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if len(raw) > MaxRecord {
		return ErrTooLarge
	}
	if exclusive {
		fd, err := syscall.Open(path, syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
		if err != nil {
			return err
		}
		f := os.NewFile(uintptr(fd), path)
		if _, err = f.Write(raw); err == nil {
			err = f.Sync()
		}
		if c := f.Close(); err == nil {
			err = c
		}
		if err != nil {
			return err
		}
		return SyncParent(path)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".mcpshka-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	if c := f.Close(); err == nil {
		err = c
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	return SyncParent(path)
}

// OpenLocked opens (creating if needed) a small private root state file and
// holds an exclusive flock on it until Close.
func OpenLocked(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CREAT|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	meta, ok := st.Sys().(*syscall.Stat_t)
	if !ok || meta.Uid != 0 || meta.Nlink != 1 || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > MaxLocked {
		f.Close()
		return nil, ErrUnsafe
	}
	if err = syscall.Flock(fd, syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// SaveJSON rewrites an open state file in place with value and syncs it.
func SaveJSON(f *os.File, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if err = f.Truncate(0); err != nil {
		return err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return err
	}
	if _, err = f.Write(raw); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	return SyncParent(f.Name())
}

// SyncParent makes a create/rename in path's directory durable.
func SyncParent(path string) error {
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

// TraversableDir makes path a root-owned 0711 directory (not a symlink):
// other UIDs may reach named children but cannot list it.
func TraversableDir(path string) error {
	if err := os.Mkdir(path, 0711); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || !info.IsDir() || int(st.Uid) != os.Geteuid() {
		return ErrUnsafe
	}
	if info.Mode().Perm() == 0711 {
		return nil // the broker's sandbox may see it read-only (30.11)
	}
	return os.Chmod(path, 0711)
}
