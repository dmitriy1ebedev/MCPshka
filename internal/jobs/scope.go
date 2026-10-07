package jobs

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	systemdRunPath    = "/usr/bin/systemd-run"
	systemctlPath     = "/usr/bin/systemctl"
	systemSliceCgroup = "/sys/fs/cgroup/system.slice"
)

func (m *Manager) EnableSystemdScopes() error {
	for _, path := range []string{systemdRunPath, systemctlPath} {
		info, err := os.Stat(path)
		if err != nil {
			return fmt.Errorf("systemd scope helper %s: %w", path, err)
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			return fmt.Errorf("systemd scope helper %s is not executable", path)
		}
	}
	if info, err := os.Stat("/run/systemd/system"); err != nil || !info.IsDir() {
		if err == nil {
			err = fmt.Errorf("not a directory")
		}
		return fmt.Errorf("systemd runtime unavailable: %w", err)
	}
	m.mu.Lock()
	m.scopeEnabled = true
	m.mu.Unlock()
	return nil
}

func (m *Manager) SystemdScopesEnabled() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.scopeEnabled
}

func buildScopedCommand(id, command string, args []string, memoryLimit int64, cpuQuotaPercent, processLimit int) (string, *exec.Cmd) {
	unit := "mcpshka-job-" + id + ".scope"
	tasksMax := processLimit * 4
	if tasksMax < 64 {
		tasksMax = 64
	}
	if tasksMax > 1024 {
		tasksMax = 1024
	}
	scopeArgs := []string{
		"--scope",
		"--quiet",
		"--wait",
		"--pipe",
		"--collect",
		"--unit=" + unit,
		"--property=MemoryMax=" + strconv.FormatInt(memoryLimit, 10),
		"--property=CPUQuota=" + strconv.Itoa(cpuQuotaPercent) + "%",
		"--property=TasksMax=" + strconv.Itoa(tasksMax),
		"--",
		command,
	}
	scopeArgs = append(scopeArgs, args...)
	return unit, exec.Command(systemdRunPath, scopeArgs...)
}

func observeScope(unit string) ProcessObservation {
	obs := ProcessObservation{ObservedAt: time.Now().UTC()}
	if !validScopeUnit(unit) {
		return obs
	}
	root := filepath.Join(systemSliceCgroup, unit)
	raw, err := os.ReadFile(filepath.Join(root, "cgroup.procs"))
	if err != nil {
		return obs
	}
	var pids []int
	for _, line := range strings.Fields(string(raw)) {
		pid, err := strconv.Atoi(line)
		if err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	if len(pids) == 0 {
		return obs
	}
	obs.Alive = true
	obs.ProcessCount = len(pids)

	if raw, err := os.ReadFile(filepath.Join(root, "memory.current")); err == nil {
		if n, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64); err == nil {
			obs.RSSBytes = n
		}
	}
	if raw, err := os.ReadFile(filepath.Join(root, "cpu.stat")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) == 2 && fields[0] == "usage_usec" {
				if usec, err := strconv.ParseUint(fields[1], 10, 64); err == nil {
					obs.CPUTicks = usec * defaultClockTicks / 1_000_000
				}
				break
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join(root, "io.stat")); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			for _, field := range strings.Fields(line) {
				name, value, ok := strings.Cut(field, "=")
				if !ok {
					continue
				}
				n, err := strconv.ParseUint(value, 10, 64)
				if err != nil {
					continue
				}
				switch name {
				case "rbytes":
					obs.ReadBytes += n
				case "wbytes":
					obs.WriteBytes += n
				}
			}
		}
	}
	if raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pids[0]), "stat")); err == nil {
		if st, err := parseProcStat(string(raw)); err == nil {
			obs.LeaderState = st.state
		}
	}
	return obs
}

func validScopeUnit(unit string) bool {
	if !strings.HasPrefix(unit, "mcpshka-job-") || !strings.HasSuffix(unit, ".scope") || len(unit) > 128 {
		return false
	}
	for _, r := range unit {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func terminateScope(unit string, signal syscall.Signal) {
	if !validScopeUnit(unit) {
		return
	}
	name := "TERM"
	if signal == syscall.SIGKILL {
		name = "KILL"
	}
	cmd := exec.Command(systemctlPath, "kill", "--kill-who=all", "--signal="+name, unit)
	_ = cmd.Run()
	if signal == syscall.SIGKILL {
		_ = exec.Command(systemctlPath, "stop", unit).Run()
	}
}
