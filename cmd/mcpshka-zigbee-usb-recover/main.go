//go:build linux

// The systemd oneshot handles only a failed Docker start after the exact
// registered coordinator returns. It never resets USB or stops a container.
package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const (
	docker   = "/usr/bin/docker"
	sock     = "unix:///run/docker.sock"
	name     = "zigbee2mqtt"
	udev     = "/usr/bin/udevadm"
	admin    = "/etc/mcpshka/zigbee-usb-event"
	stateDir = "/var/lib/mcpshka-zigbee-usb-event"
)

var (
	idRE     = regexp.MustCompile("^[0-9a-f]{64}$")
	timeRE   = regexp.MustCompile(`^20\d\d-\d\d-\d\dT\d\d:\d\d:\d\d(\.\d{1,9})?Z$`)
	pathRE   = regexp.MustCompile(`^/dev/serial/by-id/usb-SONOFF_[A-Za-z0-9_.-]{1,190}$`)
	serialRE = regexp.MustCompile(`^[A-Za-z0-9]{8,64}$`)
)

type device struct {
	Source string `json:"PathOnHost"`
	Target string `json:"PathInContainer"`
	Mode   string `json:"CgroupPermissions"`
}
type snapshot struct {
	ID    string `json:"Id"`
	Name  string
	State struct {
		Status, Error, FinishedAt         string
		ExitCode                          *int
		Running, Restarting, Paused, Dead *bool
	}
	Host struct {
		Devices []device
		Policy  struct{ Name string } `json:"RestartPolicy"`
	} `json:"HostConfig"`
}
type ops struct {
	adapter func() string
	inspect func() *snapshot
	paused  func() bool
	claim   func(string) (bool, error)
	start   func(string) error
	settle  func()
}

func episode(path string, s *snapshot) string {
	if s == nil || s.Name != "/"+name || !idRE.MatchString(s.ID) {
		return ""
	}
	v := s.State
	if v.Status != "exited" || v.ExitCode == nil || *v.ExitCode != 1 || !timeRE.MatchString(v.FinishedAt) {
		return ""
	}
	if _, e := time.Parse(time.RFC3339Nano, v.FinishedAt); e != nil {
		return ""
	}
	for _, p := range []*bool{v.Running, v.Restarting, v.Paused, v.Dead} {
		if p == nil || *p {
			return ""
		}
	}
	if s.Host.Policy.Name != "unless-stopped" || len(s.Host.Devices) != 1 || s.Host.Devices[0] != (device{path, "/dev/ttyUSB0", "rwm"}) {
		return ""
	}
	if v.Error != fmt.Sprintf("error gathering device information while adding custom device %q: no such file or directory", path) {
		return ""
	}
	return s.ID + "\x00" + v.FinishedAt
}
func recoverDevice(path string, o ops) string {
	if o.paused() {
		return "MAINTENANCE"
	}
	identity := o.adapter()
	if identity == "" {
		return "WAIT_ADAPTER"
	}
	s := o.inspect()
	observed := episode(path, s)
	if observed == "" {
		return "NO_ACTION"
	}
	o.settle()
	if o.adapter() != identity {
		return "WAIT_ADAPTER"
	}
	if episode(path, o.inspect()) != observed {
		return "CHANGED"
	}
	if o.paused() {
		return "MAINTENANCE"
	}
	if o.adapter() != identity {
		return "WAIT_ADAPTER"
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(path+"\x00"+observed)))
	ok, e := o.claim(key)
	if e != nil {
		return "OBSERVATION_HOLD"
	}
	if !ok {
		return "ALREADY_CLAIMED"
	}
	if e = o.start(s.ID); e != nil {
		return "START_UNKNOWN"
	}
	return "START_SUBMITTED"
}

type limited struct{ bytes.Buffer }

func (w *limited) Write(p []byte) (int, error) {
	if w.Len()+len(p) > 1<<20 {
		return 0, errors.New("output limit")
	}
	return w.Buffer.Write(p)
}
func run(timeout time.Duration, cmd string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	c := exec.CommandContext(ctx, cmd, args...)
	c.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	var out limited
	c.Stdout = &out
	if err := c.Run(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
func inspect() *snapshot {
	const projection = `{"Id":{{json .Id}},"Name":{{json .Name}},"State":{{json .State}},"HostConfig":{"Devices":{{json .HostConfig.Devices}},"RestartPolicy":{{json .HostConfig.RestartPolicy}}}}`
	raw, e := run(5*time.Second, docker, "--host", sock, "inspect", "--type", "container", "--format", projection, name)
	var s snapshot
	if e != nil || json.Unmarshal(raw, &s) != nil {
		return nil
	}
	return &s
}
func charIdentity(path string) string {
	link, e := os.Lstat(path)
	if e != nil || link.Mode()&os.ModeSymlink == 0 {
		return ""
	}
	var x syscall.Stat_t
	if syscall.Stat(path, &x) != nil || x.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return ""
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d", x.Dev, x.Ino, x.Rdev, x.Ctim.Sec, x.Ctim.Nsec)
}
func adapter(path, serial string) string {
	a := charIdentity(path)
	if a == "" {
		return ""
	}
	raw, e := run(5*time.Second, udev, "info", "--query=property", "--name", path)
	if e != nil {
		return ""
	}
	found := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || k != "ID_VENDOR_ID" && k != "ID_MODEL_ID" && k != "ID_SERIAL_SHORT" {
			continue
		}
		if _, duplicate := found[k]; duplicate {
			return ""
		}
		found[k] = v
	}
	if found["ID_VENDOR_ID"] != "10c4" || found["ID_MODEL_ID"] != "ea60" || found["ID_SERIAL_SHORT"] != serial || charIdentity(path) != a {
		return ""
	}
	return a
}
func marker(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
func paused() bool {
	enabled, e := marker(filepath.Join(admin, "enabled"))
	hold, h := marker(filepath.Join(admin, "maintenance"))
	return e != nil || h != nil || !enabled || hold
}
func claimEpisode(dir, key string) (bool, error) {
	if !idRE.MatchString(key) {
		return false, errors.New("invalid receipt")
	}
	d, e := os.Open(dir)
	if e != nil {
		return false, e
	}
	defer d.Close()
	entries, e := d.ReadDir(130)
	if e != nil && !errors.Is(e, io.EOF) {
		return false, e
	}
	if len(entries) >= 129 {
		return false, nil
	}
	for _, m := range entries {
		if !strings.HasPrefix(m.Name(), "attempt-") {
			continue
		}
		if m.Name() == "attempt-"+key {
			return false, nil
		}
		info, e := m.Info()
		if e != nil {
			return false, e
		}
		if !info.Mode().IsRegular() || time.Since(info.ModTime()) < 30*time.Minute {
			return false, nil
		}
	}
	fd, e := syscall.Open(filepath.Join(dir, "attempt-"+key), syscall.O_WRONLY|syscall.O_CREAT|syscall.O_EXCL|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if errors.Is(e, os.ErrExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	f := os.NewFile(uintptr(fd), "reserved")
	_, e = f.WriteString("reserved\n")
	if e == nil {
		e = f.Sync()
	}
	if closing := f.Close(); e == nil {
		e = closing
	}
	if e == nil {
		e = d.Sync()
	}
	return e == nil, e
}
func main() {
	p, serial := os.Getenv("ZIGBEE_BY_ID"), os.Getenv("ZIGBEE_USB_SERIAL")
	if !pathRE.MatchString(p) || !serialRE.MatchString(serial) {
		fmt.Println("CONFIG_HOLD")
		os.Exit(2)
	}
	fd, e := syscall.Open(filepath.Join(stateDir, "lock"), syscall.O_CREAT|syscall.O_RDWR|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0600)
	if e != nil {
		fmt.Println("OBSERVATION_HOLD")
		os.Exit(2)
	}
	defer syscall.Close(fd)
	if e = syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		fmt.Println("OBSERVATION_HOLD")
		os.Exit(2)
	}
	result := recoverDevice(p, ops{
		adapter: func() string { return adapter(p, serial) }, inspect: inspect, paused: paused,
		claim:  func(key string) (bool, error) { return claimEpisode(stateDir, key) },
		start:  func(id string) error { _, e := run(15*time.Second, docker, "--host", sock, "start", id); return e },
		settle: func() { time.Sleep(2 * time.Second) },
	})
	fmt.Println(result)
	if result == "START_UNKNOWN" || result == "OBSERVATION_HOLD" {
		os.Exit(2)
	}
}
