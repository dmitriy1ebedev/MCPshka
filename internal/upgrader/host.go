package upgrader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Sys is what the upgrader does to the host outside plain files; tests fake it.
type Sys struct {
	// Command runs a fixed argv (systemctl, broker subcommands) with a 30 s budget.
	Command func(args ...string) ([]byte, error)
	// Health probes the controller /healthz and readiness once.
	Health func(version string) error
	// Verify runs the installed controller's verify-production as the service user.
	Verify func() ([]byte, int, error)
	// Image probes the running process, not just its installed path.
	BrokerImage     func() ([]byte, error)
	ControllerImage func() ([]byte, error)
	Euid        func() int
	Sleep       func(time.Duration)
}

// HostSys is production.
func HostSys(p Paths) Sys {
	return Sys{Command: command, Health: health, Verify: verifyProduction(p), BrokerImage: brokerImage(p),
		ControllerImage: processImage(p.Controller, Writers[1]), Euid: os.Geteuid, Sleep: time.Sleep}
}

var fixedEnv = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}

func command(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = fixedEnv
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil || out.Len() > 4096 {
		return nil, fmt.Errorf("fixed operation failed: %q exit=%v stderr=%.2048s stdout=%.1024s", args, err, errb.String(), out.String())
	}
	return out.Bytes(), nil
}

func health(version string) error {
	client := &http.Client{Timeout: 2 * time.Second, Transport: &http.Transport{Proxy: nil}}
	get := func(url string, limit int64) ([]byte, error) {
		resp, err := client.Get(url)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("health endpoint returned HTTP %d", resp.StatusCode)
		}
		return io.ReadAll(io.LimitReader(resp.Body, limit))
	}
	raw, err := get("http://127.0.0.1:8765/healthz", 2048)
	if err != nil {
		return err
	}
	var h struct{ Version, Status string }
	if json.Unmarshal(raw, &h) != nil || h.Version != version || h.Status != "ok" {
		return errors.New("controller not healthy at the release version")
	}
	ready, err := get("http://127.0.0.1:8768/readyz", 32)
	if err != nil || strings.TrimSpace(string(ready)) != "ready" {
		return errors.New("tunnel not ready")
	}
	return nil
}

func verifyProduction(p Paths) func() ([]byte, int, error) {
	return func() ([]byte, int, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/sbin/runuser", "--user", "mcpshka", "--", p.Controller, "verify-production")
		cmd.Env = fixedEnv
		out, err := cmd.Output()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code, err = exit.ExitCode(), nil
		}
		return out, code, err
	}
}

func brokerImage(p Paths) func() ([]byte, error) {
	return processImage(p.Broker, Writers[0])
}

func processImage(target, unit string) func() ([]byte, error) {
	return func() ([]byte, error) {
		raw, err := command("/usr/bin/systemctl", "show", "--value", "--property=MainPID", unit)
		if err != nil {
			return nil, err
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err != nil || pid <= 0 {
			return nil, errors.New("root broker process unavailable")
		}
		exe := filepath.Join("/proc", strconv.Itoa(pid), "exe")
		if link, err := os.Readlink(exe); err != nil || link != target {
			return nil, errors.New("running process image differs from target")
		}
		f, err := os.Open(exe)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, 128<<20+1))
		if err != nil || len(b) > 128<<20 {
			return nil, errors.New("broker process image invalid")
		}
		return b, nil
	}
}

func (s Sys) active(unit string) bool {
	_, err := s.Command("/usr/bin/systemctl", "is-active", "--quiet", unit)
	return err == nil
}

func (s Sys) allActive(units []string) bool {
	for _, u := range units {
		if !s.active(u) {
			return false
		}
	}
	return true
}

// waitHealthy is the Python health(): up to 35 tries a second apart.
func (s Sys) waitHealthy(version string) error {
	for i := 0; i < 35; i++ {
		if s.allActive(Services) && s.Health(version) == nil {
			return nil
		}
		s.Sleep(time.Second)
	}
	return errors.New("controller/tunnel health timed out")
}

func syncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// create writes a new 0600 file exactly once (O_EXCL) and syncs its directory.
func create(path string, b []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	if _, err = f.Write(b); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return syncDir(filepath.Dir(path))
}

// record appends one immutable journal event.
func record(dir, state string, details map[string]any) error {
	when := strconv.FormatInt(time.Now().UnixNano(), 10)
	ev := map[string]any{"schema": JournalSchema, "state": state, "at_ns": when}
	for k, v := range details {
		ev[k] = v
	}
	raw, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	return create(filepath.Join(dir, when+"-"+state+".json"), raw)
}

// replace atomically installs data with mode at target.
func replace(target string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(target), ".mcpshka-pair-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err == nil {
		if err = f.Chmod(mode); err == nil {
			err = f.Sync()
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		return err
	}
	return syncDir(filepath.Dir(target))
}

// rootDir: a real 0700 root-owned directory (owner is root outside tests).
func rootDir(dir string, owner int) error {
	var st syscall.Stat_t
	if err := syscall.Lstat(dir, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR || int(st.Uid) != owner || st.Mode&0o7777 != 0o700 {
		return Hold("unsafe root-owned state")
	}
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != filepath.Clean(dir) {
		return Hold("unsafe root-owned state")
	}
	return nil
}

func safeLock(fd int, owner int) bool {
	var st syscall.Stat_t
	return syscall.Fstat(fd, &st) == nil && st.Mode&syscall.S_IFMT == syscall.S_IFREG && int(st.Uid) == owner && st.Nlink == 1 && st.Mode&0o022 == 0
}

// lockFile takes an exclusive non-blocking flock on a safe lock file.
func lockFile(path string, owner int, what string) (int, error) {
	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return -1, err
	}
	if !safeLock(fd, owner) {
		syscall.Close(fd)
		return -1, Hold("unsafe %s lock", what)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		syscall.Close(fd)
		return -1, fmt.Errorf("%s lock busy: %w", what, err)
	}
	return fd, nil
}

// prepareHeavyQueue keeps the shared heavy queue setgid mcpshka:mcpshka 2770.
func prepareHeavyQueue(dir string) error {
	if err := os.Mkdir(dir, 0o2770); err != nil && !os.IsExist(err) {
		return err
	}
	var st syscall.Stat_t
	if err := syscall.Lstat(dir, &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
		return Hold("unsafe heavy queue directory")
	}
	acct, err := user.Lookup("mcpshka")
	if err != nil {
		return err
	}
	uid, _ := strconv.Atoi(acct.Uid)
	gid, _ := strconv.Atoi(acct.Gid)
	if (st.Uid != 0 && int(st.Uid) != uid) || st.Mode&0o007 != 0 {
		return Hold("unsafe heavy queue directory")
	}
	if err := os.Lchown(dir, uid, gid); err != nil {
		return err
	}
	return os.Chmod(dir, 0o2770|os.ModeSetgid)
}

// scheduleCleanup never fails a healthy release.
func (s Sys) scheduleCleanup(broker string) {
	_, _ = s.Command("/usr/bin/systemd-run", "--quiet", "--collect", "--unit=mcpshka-host-cleanup", "--on-active=30s",
		"--property=RuntimeMaxSec=90s", "--property=MemoryMax=256M", "--property=CPUQuota=25%", "--property=Nice=19",
		"--property=IOSchedulingClass=idle", broker, "host-cleanup-worker")
}

// --- broker resource drop-in ---

func (p Paths) resourceParent(owner int) (bool, error) {
	parent := filepath.Dir(p.BrokerResources)
	var st syscall.Stat_t
	if err := syscall.Lstat(filepath.Dir(parent), &st); err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR || int(st.Uid) != owner || st.Mode&0o022 != 0 {
		return false, Hold("unsafe broker systemd directory")
	}
	if err := syscall.Lstat(parent, &st); os.IsNotExist(err) || errors.Is(err, syscall.ENOENT) {
		return false, nil
	} else if err != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR || int(st.Uid) != owner || st.Mode&0o022 != 0 {
		return false, Hold("unsafe broker resource drop-in directory")
	}
	return true, nil
}

func (p Paths) backupResources(work string, owner int) error {
	if _, err := p.resourceParent(owner); err != nil {
		return err
	}
	old, err := Read(p.BrokerResources, owner, 4096)
	if errors.Is(err, os.ErrNotExist) {
		return create(filepath.Join(work, "broker.resources.absent"), []byte("absent"))
	}
	if err != nil {
		return err
	}
	return create(filepath.Join(work, "broker.resources.previous"), old)
}

func (p Paths) writeResources(data []byte, owner int) error {
	ok, err := p.resourceParent(owner)
	if err != nil {
		return err
	}
	if !ok {
		if err := os.Mkdir(filepath.Dir(p.BrokerResources), 0o755); err != nil {
			return err
		}
		if ok, err = p.resourceParent(owner); err != nil || !ok {
			return Hold("failed to prepare broker unit drop-in")
		}
	}
	return replace(p.BrokerResources, data, 0o644)
}

func (s Sys) restoreResources(p Paths, work string, owner int) error {
	var old []byte
	if _, err := os.Stat(filepath.Join(work, "broker.resources.absent")); err != nil {
		if old, err = Read(filepath.Join(work, "broker.resources.previous"), owner, 4096); err != nil {
			return err
		}
	}
	current, err := Read(p.BrokerResources, owner, 4096)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if current != nil && !bytes.Equal(current, BrokerResourceText) && !bytes.Equal(current, old) {
		return Hold("foreign broker resource change")
	}
	switch {
	case old == nil && current != nil:
		if err := os.Remove(p.BrokerResources); err != nil {
			return err
		}
		if err := syncDir(filepath.Dir(p.BrokerResources)); err != nil {
			return err
		}
	case old != nil && !bytes.Equal(current, old):
		if err := p.writeResources(old, owner); err != nil {
			return err
		}
	}
	_, err = s.Command("/usr/bin/systemctl", "daemon-reload")
	return err
}

func (s Sys) resourcesHealthy() bool {
	props := make([]string, 0, len(brokerResourceShow))
	for k := range brokerResourceShow {
		props = append(props, k)
	}
	out, err := s.Command("/usr/bin/systemctl", "show", "--property="+strings.Join(props, ","), Writers[0])
	if err != nil {
		return false
	}
	seen := map[string]string{}
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if _, dup := seen[k]; !ok || dup {
			return false
		}
		seen[k] = v
	}
	if len(seen) != len(brokerResourceShow) {
		return false
	}
	for k, v := range brokerResourceShow {
		if seen[k] != v {
			return false
		}
	}
	return true
}

// --- tunnel independence (R-3) ---

func (s Sys) tunnelCoupled() (bool, error) {
	out, err := s.Command("/usr/bin/systemctl", "show", "--value", "--property=Requires,BindsTo,PartOf", Tunnel)
	if err != nil {
		return false, err
	}
	for _, f := range strings.Fields(string(out)) {
		for _, w := range Writers {
			if f == w {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s Sys) requireIndependentTunnel(p Paths) error {
	coupled, err := s.tunnelCoupled()
	if err != nil || !coupled {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p.TunnelDropIn), 0o755); err != nil {
		return err
	}
	if err := replace(p.TunnelDropIn, TunnelDropInText, 0o644); err != nil {
		return err
	}
	if _, err := s.Command("/usr/bin/systemctl", "daemon-reload"); err != nil {
		return err
	}
	if coupled, err = s.tunnelCoupled(); err != nil || coupled {
		return errors.New("tunnel unit stops with a release service: HOLD; install the updated tunnel unit")
	}
	return nil
}
