package executor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/unitbus"
)

type boundedOutput struct{ data []byte }

func (b *boundedOutput) Write(p []byte) (int, error) {
	if len(b.data)+len(p) > 8192 {
		return 0, errors.New("executor evidence budget exceeded")
	}
	b.data = append(b.data, p...)
	return len(p), nil
}
func systemctl(ctx context.Context, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Unit evidence is read on every executor request: over the bus when
	// the query is a plain show, the same text and budget either way.
	if out, ok := unitbus.Show(ctx, args...); ok {
		if len(out) > 8192 {
			return "", ErrHold
		}
		return string(out), nil
	}
	c := exec.CommandContext(ctx, "/usr/bin/systemctl", args...)
	c.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	var b boundedOutput
	c.Stdout = &b
	c.Stderr = io.Discard
	if e := c.Run(); e != nil {
		return "", ErrHold
	}
	return string(b.data), nil
}
func unitEvidence(ctx context.Context, id string) (string, error) {
	if !idPattern.MatchString(id) {
		return "", ErrHold
	}
	return systemctl(ctx, "show", "--no-pager", "--property=InvocationID", "--property=ControlGroup", "--property=MainPID", "--property=Restart", "--property=KillMode", "--property=ActiveState", "--property=LoadState", "--", "mcpshka-executor-"+id+".service")
}
func verifyUnit(raw string, i Identity, stopped bool) error {
	if len(raw) > 8192 {
		return ErrHold
	}
	m := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return ErrHold
		}
		if _, dup := m[k]; dup {
			return ErrHold
		}
		m[k] = v
	}
	if len(m) != 7 || m["InvocationID"] != i.InvocationID || m["Restart"] != "no" || m["KillMode"] != "control-group" || m["LoadState"] != "loaded" {
		return ErrHold
	}
	if stopped {
		if (m["ActiveState"] != "inactive" && m["ActiveState"] != "failed") || m["MainPID"] != "0" || (m["ControlGroup"] != "" && m["ControlGroup"] != i.Cgroup) {
			return ErrHold
		}
	} else {
		if m["ActiveState"] != "active" || m["MainPID"] != strconv.Itoa(i.PID) || m["ControlGroup"] != i.Cgroup {
			return ErrHold
		}
	}
	return nil
}
func readSmall(path string) ([]byte, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, 8193))
	if e != nil || len(b) > 8192 {
		return nil, ErrHold
	}
	return b, nil
}
func processTicks(pid int) (uint64, error) {
	if pid <= 0 {
		return 0, ErrHold
	}
	b, e := readSmall(fmt.Sprintf("/proc/%d/stat", pid))
	if e != nil {
		return 0, e
	}
	at := strings.LastIndexByte(string(b), ')')
	if at < 0 {
		return 0, ErrHold
	}
	f := strings.Fields(string(b[at+1:]))
	if len(f) < 20 {
		return 0, ErrHold
	}
	n, e := strconv.ParseUint(f[19], 10, 64)
	if e != nil || n == 0 {
		return 0, ErrHold
	}
	return n, nil
}

// SystemdFence is usable only by the root-owned controller. It never accepts a
// caller-selected PID, unit, cgroup or command: identity comes from registration.
// Missing evidence fails closed, including already stopped units after lost
// replies. Durable reconciliation must separately resolve those cases.
type SystemdFence struct{}

func (SystemdFence) StopAndVerify(ctx context.Context, id string, i Identity) error {
	if os.Geteuid() != 0 || !idPattern.MatchString(id) || !validIdentity(i) || i.Cgroup != "/system.slice/mcpshka-executor-"+id+".service" {
		return ErrHold
	}
	boot, e := readSmall("/proc/sys/kernel/random/boot_id")
	if e != nil || strings.TrimSpace(string(boot)) != i.BootID {
		return ErrHold
	}
	raw, e := unitEvidence(ctx, id)
	if e != nil {
		return e
	}
	if e = verifyUnit(raw, i, false); e != nil {
		return e
	}
	ticks, e := processTicks(i.PID)
	if e != nil || ticks != i.StartTicks {
		return ErrHold
	}
	fd, e := syscall.Open("/sys/fs/cgroup"+i.Cgroup, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return ErrHold
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || uint64(st.Dev) != i.CgroupDevice || st.Ino != i.CgroupInode {
		return ErrHold
	}
	// Pin the evidence file while the original cgroup still exists.
	events, e := syscall.Openat(fd, "cgroup.events", syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if e != nil {
		return ErrHold
	}
	f := os.NewFile(uintptr(events), "pinned-cgroup-events")
	defer f.Close()
	if _, e = systemctl(ctx, "stop", "--", "mcpshka-executor-"+id+".service"); e != nil {
		return e
	}
	raw, e = unitEvidence(ctx, id)
	if e != nil {
		return e
	}
	if e = verifyStoppedFenceUnit(raw, i, fd, st); e != nil {
		return e
	}
	ticks, e = processTicks(i.PID)
	if e == nil && ticks == i.StartTicks {
		return ErrHold
	}
	if e != nil && !os.IsNotExist(e) {
		return ErrHold
	}
	b, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil || len(b) > 4096 {
		var deleted syscall.Stat_t
		_, pathErr := os.Lstat("/sys/fs/cgroup" + i.Cgroup)
		if syscall.Fstat(fd, &deleted) != nil || !verifiedDeletedCgroup(st, deleted, os.IsNotExist(pathErr), pinnedFdDeleted(fd, i.Cgroup)) {
			return ErrHold
		}
		// The same stopped unit was verified above. A replacement path, unreadable
		// path or still-linked original directory is never disappearance evidence.
		raw, e = unitEvidence(ctx, id)
		if e != nil {
			return e
		}
		return verifyStoppedFenceUnit(raw, i, fd, st)
	}
	populated := false
	seen := false
	for _, l := range strings.Split(string(b), "\n") {
		if l == "populated 0" {
			if seen {
				return ErrHold
			}
			seen = true
		}
		if l == "populated 1" {
			populated = true
			seen = true
		}
	}
	if !seen || populated {
		return ErrHold
	}
	// Re-read systemd after kernel evidence to catch a reincarnation/repopulation.
	raw, e = unitEvidence(ctx, id)
	if e != nil {
		return e
	}
	return verifyStoppedFenceUnit(raw, i, fd, st)
}

func verifiedDeletedCgroup(original, current syscall.Stat_t, pathMissing, fdDeleted bool) bool {
	return pathMissing && fdDeleted && original.Dev == current.Dev && original.Ino == current.Ino
}
func pinnedFdDeleted(fd int, cgroup string) bool {
	link, e := os.Readlink(fmt.Sprintf("/proc/self/fd/%d", fd))
	return e == nil && link == "/sys/fs/cgroup"+cgroup+" (deleted)"
}

// Unit GC is accepted only after an acknowledged stop of the previously pinned
// invocation, with the original cgroup inode deleted and no replacement path.
func verifyStoppedFenceUnit(raw string, i Identity, fd int, original syscall.Stat_t) error {
	if verifyUnit(raw, i, true) == nil {
		return nil
	}
	if !absentUnitEvidence(raw) {
		return ErrHold
	}
	var current syscall.Stat_t
	_, pathErr := os.Lstat("/sys/fs/cgroup" + i.Cgroup)
	if syscall.Fstat(fd, &current) != nil || !verifiedDeletedCgroup(original, current, os.IsNotExist(pathErr), pinnedFdDeleted(fd, i.Cgroup)) {
		return ErrHold
	}
	return nil
}
func absentUnitEvidence(raw string) bool {
	if len(raw) > 8192 {
		return false
	}
	m := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(raw), "\n") {
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return false
		}
		if _, dup := m[k]; dup {
			return false
		}
		m[k] = v
	}
	if _, ok := m["InvocationID"]; !ok {
		return false
	}
	if _, ok := m["ControlGroup"]; !ok {
		return false
	}
	return len(m) == 7 && m["LoadState"] == "not-found" && m["ActiveState"] == "inactive" && m["MainPID"] == "0" && m["InvocationID"] == "" && m["ControlGroup"] == "" && m["Restart"] == "no" && m["KillMode"] == "control-group"
}

// ReleaseUnit clears a fenced unit's failed state. Fixed argv, bounded time;
// an already collected or inactive unit makes it a no-op.
func (SystemdFence) ReleaseUnit(ctx context.Context, id string) {
	if os.Geteuid() != 0 || !idPattern.MatchString(id) {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/systemctl", "reset-failed", "mcpshka-executor-"+id+".service")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
	_ = cmd.Run()
}
