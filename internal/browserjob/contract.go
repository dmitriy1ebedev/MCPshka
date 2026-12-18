// Package browserjob defines the fixed contract for an isolated browser worker.
// It does not expose a generic privileged command or select arbitrary paths.
package browserjob

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"

	"mcpshka/internal/browser"
	"mcpshka/internal/heavyqueue"
)

const MaxSpecBytes = 256 << 10

var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

type Request struct {
	ID             string
	SHA256         string
	TimeoutSeconds int
}

func (r Request) Validate() error {
	if !browser.ValidID(r.ID) || !digestPattern.MatchString(r.SHA256) {
		return errors.New("invalid browser job identity or digest")
	}
	if r.TimeoutSeconds < 10 || r.TimeoutSeconds > 300 {
		return errors.New("browser job timeout outside 10..300 seconds")
	}
	return nil
}

// UnitArgs creates a sibling of the controller systemd service. Only the
// broker may use this plan. The browser and its descendants are unprivileged;
// the spec digest pins the exact bytes that passed admission in the controller.
func (r Request) UnitArgs() ([]string, error) {
	if err := r.Validate(); err != nil {
		return nil, err
	}
	spec := filepath.Join(browser.StateDir, "specs", r.ID+".json")
	return heavyqueue.HeavyUnitArgs([]string{
		"--quiet", "--no-block",
		"--unit=" + unitFor(r.ID),
		"--description=" + pinnedDescription(r.ID, r.SHA256),
		"--property=Type=exec",
		"--property=User=mcpshka",
		"--property=Group=mcpshka",
		"--property=UMask=0077",
		"--property=Restart=no",
		"--property=RemainAfterExit=yes",
		"--property=StandardOutput=null",
		"--property=StandardError=null",
		"--property=KillMode=control-group",
		"--property=TasksMax=256",
		"--property=MemoryMax=1G",
		"--property=CPUQuota=150%",
		"--property=RuntimeMaxSec=" + strconv.Itoa(r.TimeoutSeconds+10) + "s",
		"--property=TimeoutStartSec=10s",
		"--property=TimeoutStopSec=5s",
		"--property=NoNewPrivileges=yes",
		"--property=PrivateTmp=yes",
		"--property=PrivateDevices=yes",
		"--property=ProtectSystem=strict",
		"--property=ProtectHome=yes",
		"--property=ReadWritePaths=" + browser.StateDir,
		WorkerExecutable, "browser-run", spec, r.SHA256,
	}), nil
}

// ReadPinnedSpec reads only one regular private file, without following
// symlinks or trusting a prior size check; callers must confine the path.
func ReadPinnedSpec(path, pin string) ([]byte, error) {
	if !digestPattern.MatchString(pin) {
		return nil, errors.New("invalid browser spec digest")
	}
	// O_NONBLOCK prevents waiting on a FIFO where the regular file should be.
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("cannot open pinned browser spec")
	}
	f := os.NewFile(uintptr(fd), "browser-spec")
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() < 1 || st.Size() > MaxSpecBytes {
		return nil, errors.New("unsafe pinned browser spec")
	}
	owner, ok := st.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != uint32(os.Geteuid()) {
		return nil, errors.New("unexpected pinned browser spec owner")
	}
	raw, err := io.ReadAll(io.LimitReader(f, MaxSpecBytes+1))
	if err != nil || len(raw) > MaxSpecBytes {
		return nil, errors.New("pinned browser spec exceeded read budget")
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != pin {
		return nil, errors.New("pinned browser spec digest mismatch")
	}
	return raw, nil
}
