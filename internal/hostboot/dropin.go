package hostboot

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func trusted(st os.FileInfo) bool {
	owner, ok := st.Sys().(*syscall.Stat_t)
	return ok && owner.Uid == uint32(os.Geteuid()) && st.Mode().Perm()&0022 == 0
}

func openDropInDir(path string, p recipe, create bool) (*os.Root, error) {
	base, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	info, err := base.Stat(".")
	if err != nil || !trusted(info) {
		return nil, errors.New("untrusted systemd directory")
	}
	dir := p.unit + ".d"
	if create {
		if err := base.Mkdir(dir, 0755); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
	}
	st, err := base.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() || !trusted(st) {
		return nil, fmt.Errorf("untrusted drop-in directory: %s", filepath.Join(path, dir))
	}
	return base.OpenRoot(dir)
}

func inspectFile(dir *os.Root, p recipe) (bool, error) {
	st, err := dir.Lstat(dropIn)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if st.Mode().IsRegular() && trusted(st) && st.Size() == int64(len(p.content)) {
		file, err := dir.OpenFile(dropIn, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
		if err != nil {
			return false, err
		}
		defer file.Close()
		raw, err := io.ReadAll(io.LimitReader(file, int64(len(p.content)+1)))
		if err != nil {
			return false, err
		}
		if string(raw) == p.content {
			return true, nil
		}
	}
	return false, fmt.Errorf("drop-in conflict: %s", filepath.Join(dir.Name(), dropIn))
}

func filePresent(path string, p recipe) (bool, error) {
	dir, err := openDropInDir(path, p, false)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer dir.Close()
	return inspectFile(dir, p)
}

func changeFile(path string, p recipe, create bool) error {
	dir, err := openDropInDir(path, p, create)
	if errors.Is(err, os.ErrNotExist) && !create {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	present, err := inspectFile(dir, p)
	if err != nil || present == create {
		return err
	}
	if !create {
		if err := dir.Remove(dropIn); err != nil {
			return err
		}
		return syncDir(dir)
	}
	tmp := ".mcpshka-" + rand.Text()
	file, err := dir.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	defer dir.Remove(tmp)
	_, writeErr := file.WriteString(p.content)
	err = errors.Join(writeErr, file.Sync(), file.Close())
	if err != nil {
		return err
	}
	// Publish only if the destination does not exist. An administrator's
	// concurrent edit at the same path must survive unchanged.
	if err := dir.Link(tmp, dropIn); err != nil {
		return err
	}
	return syncDir(dir)
}

func syncDir(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
