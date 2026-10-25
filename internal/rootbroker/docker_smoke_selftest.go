package rootbroker

import (
	"context"
	"os"
	"strings"
	"time"
)

// SelfTestCheck is one observed precondition of a capability self-test.
type SelfTestCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail,omitempty"`
}

// SelfTestResult is what a capability proves about itself when run as the
// UID that serves it. State is ready only when every check passed; a failed
// check that the capability cannot run without makes it blocked.
type SelfTestResult struct {
	Capability string          `json:"capability"`
	State      string          `json:"state"`
	UID        int             `json:"uid"`
	Checks     []SelfTestCheck `json:"checks"`
	CapturedAt time.Time       `json:"captured_at"`
}

func selfTestState(checks []SelfTestCheck, required map[string]bool) string {
	state := "ready"
	for _, c := range checks {
		if c.OK {
			continue
		}
		if required[c.Name] {
			return "blocked"
		}
		state = "degraded"
	}
	return state
}

// dockerSmokeSelfTest repeats what startDockerSmoke and its worker need, as
// the broker itself: a writable state directory under the executor authority
// root (BUG-106 moved it there), the root-owned worker helper, systemd-run
// and a reachable dockerd. The probe file is removed again.
func dockerSmokeSelfTest(ctx context.Context) SelfTestResult {
	var checks []SelfTestCheck
	add := func(name string, err error) {
		c := SelfTestCheck{Name: name, OK: err == nil}
		if err != nil {
			c.Detail = tail(err.Error(), 200)
		}
		checks = append(checks, c)
	}
	add("state_dir_writable", probeWritableDir(dockerSmokeRoot))
	add("worker_helper", validateRootOwnedExecutable(executorHelper))
	add("systemd_run", executableFile("/usr/bin/systemd-run"))
	// The heavy queue belongs to the controller: the worker unit gets it as a
	// ReadWritePath and the controller reports queue positions, so the
	// broker's own view of it is not a precondition.
	dctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	out, err := dockerCommand(dctx, []string{"PATH=/usr/bin:/bin", "LANG=C"}, nil, "version", "--format", "{{.Server.Version}}")
	if err == nil && strings.TrimSpace(out) == "" {
		err = os.ErrNotExist
	}
	add("dockerd", err)
	required := map[string]bool{"state_dir_writable": true, "worker_helper": true, "systemd_run": true, "dockerd": true}
	return SelfTestResult{Capability: "docker_smoke", State: selfTestState(checks, required), UID: os.Geteuid(), Checks: checks, CapturedAt: time.Now().UTC()}
}

func probeWritableDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".selftest-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_, werr := f.WriteString("selftest\n")
	cerr := f.Close()
	rerr := os.Remove(name)
	for _, e := range []error{werr, cerr, rerr} {
		if e != nil {
			return e
		}
	}
	return nil
}

func executableFile(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		return os.ErrPermission
	}
	return nil
}
