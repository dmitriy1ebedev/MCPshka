package upgrader

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

type fakeHost struct {
	t         *testing.T
	p         Paths
	active    map[string]bool
	calls     []string
	unhealthy bool
	coupled   bool
	verifyOK  bool
}

func (f *fakeHost) sys() Sys {
	return Sys{
		Command: func(args ...string) ([]byte, error) {
			f.calls = append(f.calls, strings.Join(args, " "))
			switch {
			case len(args) >= 3 && args[1] == "is-active":
				if f.active[args[len(args)-1]] {
					return nil, nil
				}
				return nil, errors.New("inactive")
			case len(args) == 3 && args[1] == "stop":
				f.active[args[2]] = false
			case len(args) == 3 && args[1] == "start":
				f.active[args[2]] = true
			case len(args) >= 4 && args[1] == "show" && args[len(args)-1] == Tunnel:
				if f.coupled {
					if _, err := os.Stat(f.p.TunnelDropIn); err != nil {
						return []byte("mcpshka.service\n"), nil
					}
				}
				return []byte("\n\n\n"), nil
			case len(args) == 4 && args[1] == "show" && args[2] == "--property=ActiveState,MainPID":
				return []byte("ActiveState=inactive\nMainPID=0\n"), nil
			case len(args) >= 3 && args[1] == "show":
				return []byte("CPUQuotaPerSecUSec=1s\nCPUWeight=400\nIOWeight=400\nTasksMax=96\n"), nil
			}
			return nil, nil
		},
		Health: func(string) error {
			if f.unhealthy {
				return errors.New("down")
			}
			return nil
		},
		Verify: func() ([]byte, int, error) {
			return []byte(`{"ok":true,"installed_version":"0.27.2","rollback_version":"0.27.1","checks":[{"name":"a","ok":true}]}`), 0, nil
		},
		BrokerImage: func() ([]byte, error) { return os.ReadFile(f.p.Broker) },
		ControllerImage: func() ([]byte, error) { return os.ReadFile(f.p.Controller) },
		Euid:        os.Geteuid,
		Sleep:       func(time.Duration) {},
	}
}

func setup(t *testing.T) (Upgrader, *fakeHost, Plan) {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(d, 0700); err != nil {
		t.Fatal(err)
	}
	p := Paths{
		Bin: filepath.Join(d, "bin"), Root: filepath.Join(d, "root"), Lock: filepath.Join(d, "deploy.lock"),
		ReleaseReports: filepath.Join(d, "release-reports"),
		Controller: filepath.Join(d, "usr/mcpshka"), Broker: filepath.Join(d, "libexec/broker"),
		Gate: filepath.Join(d, "libexec/gate"), Guarded: filepath.Join(d, "libexec/guarded"),

		BrokerResources: filepath.Join(d, "systemd/broker.d/90.conf"), TunnelDropIn: filepath.Join(d, "systemd/tunnel.d/50.conf"),
		HeavyDir: filepath.Join(d, "heavy"),
	}
	for _, dir := range []string{p.Bin, filepath.Dir(p.Controller), filepath.Dir(p.Broker), filepath.Join(d, "systemd")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{p.Root, p.ReleaseReports} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	put := func(path, body string) string {
		if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return SHA([]byte(body))
	}
	pl := Plan{Schema: NativePlanSchema, OperationID: strings.Repeat("a", 32), Version: "0.27.2", CurrentVersion: "0.27.1", CIRun: 7, SourceTree: strings.Repeat("b", 40)}
	pl.CurrentController = put(p.Controller, "old controller")
	pl.CurrentBroker = put(p.Broker, "old broker")
	put(p.Gate, "old gate")
	put(p.Guarded, "old guarded")
	put(p.RollbackReference(), "prior rollback")
	pl.Controller, pl.Broker = SHA([]byte("new controller")), SHA([]byte("new broker"))
	pl.ControllerCandidate = filepath.Join(p.Bin, "mcpshka-0.27.2."+pl.Controller[:12]+".candidate")
	pl.BrokerCandidate = filepath.Join(p.Bin, "mcpshka-broker-0.27.2."+pl.Broker[:12]+".candidate")
	put(pl.ControllerCandidate, "new controller")
	put(pl.BrokerCandidate, "new broker")
	raw, _ := json.Marshal(pl)
	if err := os.WriteFile(p.PlanFile("0.27.2"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	f := &fakeHost{t: t, p: p, active: map[string]bool{}}
	for _, s := range Services {
		f.active[s] = true
	}
	return Upgrader{P: p, S: f.sys(), Version: "0.27.2", Owner: os.Geteuid(),
		Queue: func(dir string) error { return os.MkdirAll(dir, 0o700) }}, f, pl
}

func content(t *testing.T, path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCheckThenApplySucceeds(t *testing.T) {
	u, f, _ := setup(t)
	f.coupled = true
	res, err := u.Run(true)
	if err != nil || res["state"] != "READY" {
		t.Fatalf("check: %v %v", res, err)
	}
	if !bytes.Equal([]byte(content(t, u.P.TunnelDropIn)), TunnelDropInText) {
		t.Fatal("check must decouple the tunnel")
	}
	res, err = u.Run(false)
	if err != nil || res["state"] != "SUCCEEDED" {
		t.Fatalf("apply: %v %v", res, err)
	}
	for path, want := range map[string]string{u.P.Controller: "new controller", u.P.Broker: "new broker", u.P.Gate: "old gate",
		u.P.Guarded: "old guarded", u.P.RollbackReference(): "old controller"} {
		if got := content(t, path); got != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
	st, err := u.Status()
	if err != nil || st["state"] != "SUCCEEDED" {
		t.Fatalf("status: %v %v", st, err)
	}
	if _, err := u.Run(false); err == nil {
		t.Fatal("replaying an operation must fail")
	}
	back, err := u.Rollback("")
	if err != nil || back["state"] != "ROLLED_BACK" || content(t, u.P.Controller) != "old controller" || content(t, u.P.Broker) != "old broker" {
		t.Fatalf("explicit rollback: %v %v", back, err)
	}
	if content(t, u.P.RollbackReference()) != "prior rollback" {
		t.Fatal("prior rollback image lost")
	}
}

func TestUnhealthyReleaseRollsBack(t *testing.T) {
	u, _, pl := setup(t)
	candidateStarted := false
	u.S.Health = func(version string) error {
		candidateStarted = candidateStarted || version == pl.Version
		if candidateStarted {
			return errors.New("down")
		}
		return nil
	}
	_, err := u.Run(false)
	if err == nil || !strings.Contains(err.Error(), "rollback") {
		t.Fatalf("err = %v", err)
	}
	// health is still down, so rollback health fails too: UNKNOWN, files restored.
	if content(t, u.P.Controller) != "old controller" || content(t, u.P.Broker) != "old broker" || content(t, u.P.Gate) != "old gate" {
		t.Fatal("images not restored")
	}
	if _, err := os.Stat(u.P.BrokerResources); !os.IsNotExist(err) {
		t.Fatal("resource drop-in must be removed when it was absent")
	}
}

func TestVerifierFailureRollsBackVerified(t *testing.T) {
	u, _, _ := setup(t)
	u.S.Verify = func() ([]byte, int, error) {
		return []byte(`{"ok":false,"checks":[{"name":"routes","ok":false,"detail":"x"}]}`), 1, nil
	}
	_, err := u.Run(false)
	if err == nil || !strings.Contains(err.Error(), "rollback verified") || !strings.Contains(err.Error(), "routes") {
		t.Fatalf("err = %v", err)
	}
	st, err := u.Status()
	if err != nil || st["state"] != "ROLLED_BACK" {
		t.Fatalf("status: %v %v", st, err)
	}
}

func TestChangedCandidateHolds(t *testing.T) {
	u, _, pl := setup(t)
	if err := os.WriteFile(pl.BrokerCandidate, []byte("other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := u.Run(true); err == nil || !strings.Contains(err.Error(), "HOLD") {
		t.Fatalf("err = %v", err)
	}
}

func TestParsePlanRefusesDuplicatesAndExtras(t *testing.T) {
	u, _, pl := setup(t)
	raw, _ := json.Marshal(pl)
	dup := append([]byte(`{"version":"0.27.2",`), raw[1:]...)
	if _, err := u.P.ParsePlan(dup); err == nil {
		t.Fatal("duplicate accepted")
	}
	extra := append(bytes.Clone(bytes.TrimSuffix(raw, []byte("}"))), []byte(`,"x":1}`)...)
	if _, err := u.P.ParsePlan(extra); err == nil {
		t.Fatal("extra field accepted")
	}
	if _, err := u.P.ParsePlan(raw); err != nil {
		t.Fatal(err)
	}
}

func TestCheckHonorsBothLocks(t *testing.T) {
	u, _, _ := setup(t)
	for _, path := range []string{u.P.Lock, filepath.Join(u.P.Root, "ha-automations.lock")} {
		fd, err := lockFile(path, u.Owner, "test")
		if err != nil {
			t.Fatal(err)
		}
		_, err = u.Run(true)
		syscall.Close(fd)
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			t.Fatalf("held lock %s did not block check: %v", filepath.Base(path), err)
		}
	}
}

func TestCheckRejectsChangedPlanDigest(t *testing.T) {
	u, _, _ := setup(t)
	u.PlanSHA = strings.Repeat("0", 64)
	if _, err := u.Run(true); err == nil || !strings.Contains(err.Error(), "manifest digest") {
		t.Fatalf("err = %v", err)
	}
}

func TestRollbackReadsLegacyPlanAndAudit(t *testing.T) {
	u, _, pl := setup(t)
	if _, err := u.Run(false); err != nil {
		t.Fatal(err)
	}
	if err := u.VerifyCompleted(pl.OperationID); err != nil {
		t.Fatal(err)
	}
	pl.Schema = PlanSchema
	pl.HelperSHA = SHA([]byte("historical coordinator"))
	work := filepath.Join(u.P.Audit(), pl.OperationID)
	for name, pair := range map[string]struct {
		path                string
		previous, installed *string
	}{
		"gate":    {u.P.Gate, &pl.CurrentGateSHA, &pl.GateSHA},
		"guarded": {u.P.Guarded, &pl.CurrentGuardedSHA, &pl.GuardedSHA},
	} {
		previous := content(t, pair.path)
		*pair.previous = SHA([]byte(previous))
		if err := create(filepath.Join(work, name+".previous"), []byte(previous)); err != nil {
			t.Fatal(err)
		}
		current := []byte("updated " + name)
		*pair.installed = SHA(current)
		if err := replace(pair.path, current, 0755); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(pl)
	if err != nil {
		t.Fatal(err)
	}
	if err := replace(u.P.PlanFile(pl.Version), raw, 0600); err != nil {
		t.Fatal(err)
	}
	result, err := u.Rollback("0.27.1")
	if err != nil || result["state"] != "ROLLED_BACK" || content(t, u.P.Gate) != "old gate" ||
		content(t, u.P.Guarded) != "old guarded" || u.VerifyCompleted(pl.OperationID) == nil {
		t.Fatalf("historical rollback: %v %v", result, err)
	}
}

func TestUnhealthyBaselineBlocksBeforeWriterStop(t *testing.T) {
	for _, tc := range []struct {
		name      string
		checkOnly bool
	}{{"check", true}, {"apply", false}} {
		t.Run(tc.name, func(t *testing.T) {
			u, f, pl := setup(t)
			f.coupled = true
			u.S.Health = func(version string) error {
				if version == pl.CurrentVersion {
					return errors.New("tunnel not ready")
				}
				return nil
			}
			_, err := u.Run(tc.checkOnly)
			if err == nil || !strings.Contains(err.Error(), "current release readiness") {
				t.Errorf("expected baseline HOLD, got %v", err)
			}
			for _, call := range f.calls {
				if strings.Contains(call, " stop ") || strings.Contains(call, "daemon-reload") {
					t.Errorf("host mutated before readiness: %s", call)
				}
			}
			if content(t, u.P.Controller) != "old controller" || content(t, u.P.Broker) != "old broker" {
				t.Error("writer images changed on an unready baseline")
			}
			if _, err := os.Stat(u.P.Audit()); !os.IsNotExist(err) {
				t.Errorf("attempt should not allocate an apply audit: %v", err)
			}
		})
	}
}
