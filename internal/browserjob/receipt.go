package browserjob

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
)

var invocationPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

func (t Transport) readRecord(name string, limit int64) ([]byte, error) {
	fd, err := syscall.Open(filepath.Join(t.StateDir, name), syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) || !st.Mode().IsRegular() ||
		st.Mode().Perm() != 0600 || st.Size() < 1 || st.Size() > limit {
		return nil, errors.New("unsafe browser broker record")
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) != st.Size() {
		return nil, errors.New("browser broker record size changed")
	}
	return raw, nil
}

func (t Transport) storeOnce(name string, data []byte) error {
	path := filepath.Join(t.StateDir, name)
	if raw, err := t.readRecord(name, int64(len(data))); err == nil {
		if bytes.Equal(raw, data) {
			return nil
		}
		return errors.New("browser broker record conflict")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(t.StateDir, ".browser-record-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Link(f.Name(), path); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		raw, readErr := t.readRecord(name, int64(len(data)))
		if readErr != nil || !bytes.Equal(raw, data) {
			return errors.New("browser broker record conflict")
		}
	}
	dir, err := os.Open(t.StateDir)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func validTerminal(s Status) bool {
	if !s.ResourcesReleased {
		return false
	}
	switch s.State {
	case "done":
		return s.ExitCode != nil && *s.ExitCode == 0
	case "failed":
		return s.ExitCode != nil && *s.ExitCode >= 1 && *s.ExitCode <= 255
	case "timed_out", "cancelled":
		return s.ExitCode == nil
	default:
		return false
	}
}

func (t Transport) recordTerminal(id string, status Status) error {
	if !validTerminal(status) {
		return errors.New("cannot record an unverified terminal browser state")
	}
	raw, err := json.Marshal(status)
	if err != nil {
		return err
	}
	return t.storeOnce(id+".terminal", raw)
}

func (t Transport) terminalReceipt(id string) (Status, bool, error) {
	raw, err := t.readRecord(id+".terminal", 256)
	if errors.Is(err, os.ErrNotExist) {
		return Status{}, false, nil
	}
	if err != nil {
		return Status{}, false, err
	}
	var status Status
	if json.Unmarshal(raw, &status) != nil || !validTerminal(status) {
		return Status{}, false, errors.New("invalid terminal browser receipt")
	}
	return status, true, nil
}
