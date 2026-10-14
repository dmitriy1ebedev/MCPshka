package executor

import (
	"context"
	"io"
	"os"
	"strings"
	"syscall"
)

// VerifyStopped observes a previously registered incarnation without issuing
// stop/start/kill. Its caller must hold closed durable launch admission.
func (SystemdFence) VerifyStopped(ctx context.Context, id string, i Identity) error {
	if os.Geteuid() != 0 || !idPattern.MatchString(id) || !validIdentity(i) || i.Cgroup != "/system.slice/mcpshka-executor-"+id+".service" {
		return ErrHold
	}
	boot, err := readSmall("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return ErrHold
	}
	currentBoot := strings.TrimSpace(string(boot))
	if !bootIDValid(currentBoot) {
		return ErrHold
	}
	var mount syscall.Statfs_t
	if syscall.Statfs("/sys/fs/cgroup", &mount) != nil || mount.Type != 0x63677270 {
		return ErrHold
	}
	for range 2 {
		if currentBoot == i.BootID {
			ticks, e := processTicks(i.PID)
			if (e == nil && ticks == i.StartTicks) || (e != nil && !os.IsNotExist(e)) {
				return ErrHold
			}
		}
		raw, e := unitEvidence(ctx, id)
		if e != nil || !recoveryUnitSafe(raw, i, currentBoot) {
			return ErrHold
		}
		if e = emptyOriginalCgroup(i, currentBoot != i.BootID); e != nil {
			return e
		}
		endBoot, e := readSmall("/proc/sys/kernel/random/boot_id")
		if e != nil || strings.TrimSpace(string(endBoot)) != currentBoot {
			return ErrHold
		}
		raw, e = unitEvidence(ctx, id)
		if e != nil || !recoveryUnitSafe(raw, i, currentBoot) {
			return ErrHold
		}
		var endMount syscall.Statfs_t
		if syscall.Statfs("/sys/fs/cgroup", &endMount) != nil || endMount.Type != mount.Type || endMount.Fsid != mount.Fsid {
			return ErrHold
		}
	}
	return nil
}

func bootIDValid(id string) bool {
	// Reuse the exact identity validator rather than accepting arbitrary boot text.
	i := Identity{BootID: id, InvocationID: strings.Repeat("a", 32), PID: 1, StartTicks: 1, CgroupDevice: 1, CgroupInode: 1, Cgroup: "/system.slice/mcpshka-executor-" + strings.Repeat("a", 32) + ".service"}
	return validIdentity(i)
}

func recoveryUnitSafe(raw string, i Identity, currentBoot string) bool {
	if !bootIDValid(currentBoot) {
		return false
	}
	if currentBoot != i.BootID {
		return absentUnitEvidence(raw)
	}
	return verifyUnit(raw, i, true) == nil || absentUnitEvidence(raw)
}

func emptyOriginalCgroup(i Identity, rebooted bool) error {
	path := "/sys/fs/cgroup" + i.Cgroup
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		if err != syscall.ENOENT {
			return ErrHold
		}
		_, e := os.Lstat(path)
		if !os.IsNotExist(e) {
			return ErrHold
		}
		return nil
	}
	defer syscall.Close(fd)
	if rebooted {
		return ErrHold
	}
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || uint64(st.Dev) != i.CgroupDevice || st.Ino != i.CgroupInode {
		return ErrHold
	}
	events, err := syscall.Openat(fd, "cgroup.events", syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
	if err != nil {
		return ErrHold
	}
	f := os.NewFile(uintptr(events), "reconciled-cgroup-events")
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 || !emptyCgroupEvents(string(b)) {
		return ErrHold
	}
	var pathStat syscall.Stat_t
	if syscall.Lstat(path, &pathStat) != nil || pathStat.Dev != st.Dev || pathStat.Ino != st.Ino {
		return ErrHold
	}
	return nil
}

func emptyCgroupEvents(raw string) bool {
	seen := false
	for _, line := range strings.Split(raw, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == "populated" {
			if seen || len(fields) != 2 || fields[1] != "0" {
				return false
			}
			seen = true
		}
	}
	return seen
}
