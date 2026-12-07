package upgrader

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// Upgrader runs one version's plan.
type Upgrader struct {
	P       Paths
	S       Sys
	Version string
	// HelperSource is the reviewed coordinated-upgrade.py staged for this
	// version; while the plan still pins it, Go installs it unchanged.
	HelperSource string
	// Owner is the uid every privileged file must belong to (0 outside tests).
	Owner int
	// Queue prepares the shared heavy queue; nil is production.
	Queue func(dir string) error
}

// Result is the JSON the helper prints.
type Result map[string]any

func (u Upgrader) plan() (Plan, error) {
	if !VersionRE.MatchString(u.Version) {
		return Plan{}, errors.New("invalid version")
	}
	raw, err := Read(u.P.PlanFile(u.Version), anyOwner, 16384)
	if err != nil {
		return Plan{}, err
	}
	pl, err := u.P.ParsePlan(raw)
	if err != nil {
		return Plan{}, err
	}
	if pl.Version != u.Version {
		return Plan{}, Hold("manifest version differs from invocation")
	}
	return pl, nil
}

func (u Upgrader) images(pl Plan) (cand, old [2][]byte, err error) {
	for i, path := range []string{pl.ControllerCandidate, pl.BrokerCandidate} {
		if cand[i], err = Read(path, anyOwner, 128<<20); err != nil {
			return
		}
	}
	for i, path := range []string{u.P.Controller, u.P.Broker} {
		if old[i], err = Read(path, u.Owner, 128<<20); err != nil {
			return
		}
	}
	if SHA(cand[0]) != pl.Controller || SHA(cand[1]) != pl.Broker || SHA(old[0]) != pl.CurrentController || SHA(old[1]) != pl.CurrentBroker {
		err = Hold("current or candidate SHA changed")
	}
	return
}

func (u Upgrader) locks() (func(), error) {
	if err := rootDir(u.P.Root, u.Owner); err != nil {
		return nil, err
	}
	deploy, err := lockFile(u.P.Lock, u.Owner, "deploy")
	if err != nil {
		return nil, err
	}
	task, err := lockFile(filepath.Join(u.P.Root, "ha-automations.lock"), u.Owner, "privileged task exclusion")
	if err != nil {
		syscall.Close(deploy)
		return nil, err
	}
	return func() { syscall.Close(task); syscall.Close(deploy) }, nil
}

// Run is upgrade(check_only) of the Python helper.
func (u Upgrader) Run(checkOnly bool) (Result, error) {
	if u.S.Euid() != u.Owner {
		return nil, errors.New("independent human root authorization required")
	}
	pl, err := u.plan()
	if err != nil {
		return nil, err
	}
	helper, err := Read(u.HelperSource, anyOwner, 1<<20)
	if err != nil || SHA(helper) != pl.HelperSHA {
		return nil, errors.New("coordinated root updater digest differs from approved plan")
	}
	if err := rootDir(u.P.Root, u.Owner); err != nil {
		return nil, err
	}
	var fs syscall.Statfs_t
	if err := syscall.Statfs(u.P.Root, &fs); err != nil {
		return nil, err
	}
	free, total := int64(fs.Bavail)*int64(fs.Frsize), int64(fs.Blocks)*int64(fs.Frsize)
	if free < max(3<<30, total/10)+512<<20 {
		return nil, Hold("insufficient rollback disk reserve")
	}
	unlock, err := u.locks()
	if err != nil {
		return nil, err
	}
	defer unlock()
	cand, old, err := u.images(pl)
	if err != nil {
		return nil, err
	}
	gateNew, err := Read(u.P.GateSource, anyOwner, 8<<20)
	if err != nil {
		return nil, err
	}
	guardedNew, err := Read(u.P.GuardedSource, anyOwner, 8<<20)
	if err != nil {
		return nil, err
	}
	gateOld, err := Read(u.P.Gate, u.Owner, 8<<20)
	if err != nil {
		return nil, err
	}
	guardedOld, err := Read(u.P.Guarded, u.Owner, 8<<20)
	if err != nil {
		return nil, err
	}
	if SHA(gateNew) != pl.GateSHA || SHA(guardedNew) != pl.GuardedSHA || SHA(gateOld) != pl.CurrentGateSHA || SHA(guardedOld) != pl.CurrentGuardedSHA {
		return nil, Hold("release authority helper/source hash mismatch")
	}
	if !u.S.allActive(Services) {
		return nil, errors.New("critical service not running")
	}
	if err := u.S.requireIndependentTunnel(u.P); err != nil {
		return nil, err
	}
	if checkOnly {
		return Result{"state": "READY", "operation_id": pl.OperationID, "version": pl.Version}, nil
	}
	if err := os.Mkdir(u.P.Audit(), 0o700); err != nil && !os.IsExist(err) {
		return nil, err
	}
	if err := rootDir(u.P.Audit(), u.Owner); err != nil {
		return nil, err
	}
	work := filepath.Join(u.P.Audit(), pl.OperationID)
	if err := os.Mkdir(work, 0o700); err != nil { // replay or UNKNOWN must fail
		return nil, err
	}
	if err := syncDir(u.P.Audit()); err != nil {
		return nil, err
	}
	steps := []func() error{
		func() error { return record(work, "PREPARED", nil) },
		func() error { return create(filepath.Join(work, "controller.previous"), old[0]) },
		func() error { return create(filepath.Join(work, "broker.previous"), old[1]) },
		func() error {
			prior, err := Read(u.P.RollbackReference(), u.Owner, 128<<20)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			return create(filepath.Join(work, "controller.prior-rollback"), prior)
		},
		func() error { return create(filepath.Join(work, "gate.previous"), gateOld) },
		func() error { return create(filepath.Join(work, "guarded.previous"), guardedOld) },
		func() error { return u.P.backupResources(work, u.Owner) },
		func() error { return record(work, "BACKED_UP", nil) },
		func() error {
			again, _, err := u.images(pl)
			if err != nil || !bytes.Equal(again[0], cand[0]) || !bytes.Equal(again[1], cand[1]) {
				return errors.New("candidate changed since backup")
			}
			return nil
		},
		func() error { return u.sealHelper(pl, helper) },
		func() error { return u.heavyQueue() },
		func() error { return record(work, "HELPER_SEALED", nil) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	swapped, priority := false, false
	checks, err := func() ([]string, error) {
		for i := len(Writers) - 1; i >= 0; i-- {
			if _, err := u.S.Command("/usr/bin/systemctl", "stop", Writers[i]); err != nil {
				return nil, err
			}
		}
		for _, w := range Writers {
			if u.S.active(w) {
				return nil, errors.New("old writer still live")
			}
		}
		if err := record(work, "FENCED", nil); err != nil {
			return nil, err
		}
		if err := record(work, "SWAPPING", nil); err != nil {
			return nil, err
		}
		swapped = true
		for _, r := range []struct {
			target string
			data   []byte
		}{{u.P.Gate, gateNew}, {u.P.Guarded, guardedNew}, {u.P.Broker, cand[1]}, {u.P.Controller, cand[0]}} {
			if err := replace(r.target, r.data, 0o755); err != nil {
				return nil, err
			}
		}
		if err := u.P.writeResources(BrokerResourceText, u.Owner); err != nil {
			return nil, err
		}
		if _, err := u.S.Command("/usr/bin/systemctl", "daemon-reload"); err != nil {
			return nil, err
		}
		if b, err := Read(u.P.Broker, u.Owner, 128<<20); err != nil || SHA(b) != pl.Broker {
			return nil, Hold("foreign broker before priority installation")
		}
		priority = true
		if _, err := u.S.Command(u.P.Broker, "home-priority", "--startup"); err != nil {
			return nil, err
		}
		for _, s := range Services {
			if _, err := u.S.Command("/usr/bin/systemctl", "start", s); err != nil {
				return nil, err
			}
		}
		if err := u.S.waitHealthy(pl.Version); err != nil {
			return nil, err
		}
		if img, err := u.S.BrokerImage(); err != nil || SHA(img) != pl.Broker {
			return nil, errors.New("running broker executable hash mismatch")
		}
		if !u.S.resourcesHealthy() {
			return nil, errors.New("running broker resource limits differ from release")
		}
		for target, want := range map[string]string{u.P.Broker: pl.Broker, u.P.Controller: pl.Controller, u.P.Gate: pl.GateSHA, u.P.Guarded: pl.GuardedSHA} {
			if b, err := Read(target, u.Owner, 128<<20); err != nil || SHA(b) != want {
				return nil, errors.New("installed controller/broker/gate/helper checksum mismatch")
			}
		}
		if err := replace(u.P.RollbackReference(), old[0], 0o755); err != nil {
			return nil, err
		}
		return u.verifyInstalled(pl)
	}()
	if err == nil {
		if err = record(work, "SUCCEEDED", map[string]any{"smoke_checks": checks}); err == nil {
			u.S.scheduleCleanup(u.P.Broker)
			return Result{"state": "SUCCEEDED", "version": pl.Version, "operation_id": pl.OperationID}, nil
		}
	}
	failure := map[string]any{"error": truncate(err.Error(), 2048), "traceback": ""}
	_ = record(work, "APPLY_FAILED", failure)
	errs := u.rollback(work, pl, swapped, priority)
	state := "ROLLED_BACK"
	if len(errs) > 0 {
		state = "ROLLBACK_FAILED"
	}
	failure["rollback_errors"], failure["rolled_back_to"] = errs, pl.CurrentVersion
	_ = record(work, state, failure)
	if len(errs) > 0 {
		return nil, fmt.Errorf("rollback UNKNOWN; keep journal and inspect root host: %v; %v", err, errs)
	}
	return nil, fmt.Errorf("paired upgrade failed; rollback verified: %v", err)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (u Upgrader) sealHelper(pl Plan, helper []byte) error {
	installed, err := Read(u.P.Helper, u.Owner, 1<<20)
	if err == nil {
		if SHA(installed) != pl.HelperSHA {
			return Hold("installed root helper differs")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := replace(u.P.Helper, helper, 0o755); err != nil {
		return err
	}
	if b, err := Read(u.P.Helper, u.Owner, 1<<20); err != nil || SHA(b) != pl.HelperSHA {
		return Hold("root helper installation failed")
	}
	return nil
}

// verifyInstalled runs the installed controller's production verifier.
func (u Upgrader) verifyInstalled(pl Plan) ([]string, error) {
	out, code, err := u.S.Verify()
	if err != nil {
		return nil, err
	}
	if len(out) > 16384 {
		return nil, errors.New("installed production verifier output exceeds limit")
	}
	var report struct {
		OK               *bool  `json:"ok"`
		InstalledVersion string `json:"installed_version"`
		RollbackVersion  string `json:"rollback_version"`
		Checks           []struct {
			Name   string `json:"name"`
			OK     *bool  `json:"ok"`
			Detail any    `json:"detail"`
		} `json:"checks"`
	}
	parsed := json.Unmarshal(out, &report) == nil
	if code != 0 {
		var bad []string
		for _, c := range report.Checks {
			if c.OK == nil || !*c.OK {
				bad = append(bad, fmt.Sprintf("%.40s: %.160v", c.Name, c.Detail))
			}
		}
		msg := fmt.Sprintf("installed production verifier failed (exit %d)", code)
		if parsed && len(bad) > 0 {
			msg += "; failed: " + strings.Join(bad[:min(6, len(bad))], " | ")
		}
		return nil, errors.New(msg)
	}
	if !parsed || report.OK == nil || !*report.OK || report.InstalledVersion != pl.Version || report.RollbackVersion != pl.CurrentVersion {
		return nil, errors.New("installed production verifier did not prove the installed and rollback versions")
	}
	if len(report.Checks) == 0 {
		return nil, errors.New("installed verifier has no check results")
	}
	var names []string
	for _, c := range report.Checks {
		if c.OK != nil && *c.OK {
			names = append(names, c.Name)
		}
	}
	return names, nil
}

// rollback restores the previous pair; every step is attempted and reported.
func (u Upgrader) rollback(work string, pl Plan, swapped, priority bool) []map[string]string {
	var errs []map[string]string
	attempt := func(step string, fn func() error) bool {
		if err := fn(); err != nil {
			errs = append(errs, map[string]string{"step": step, "error": truncate(err.Error(), 2048)})
			return false
		}
		return true
	}
	restore := func(target, backup, current, previous string) func() error {
		return func() error {
			b, err := Read(target, u.Owner, 128<<20)
			if err != nil {
				return err
			}
			if s := SHA(b); s != current && s != previous {
				return Hold("foreign installed image/helper")
			}
			saved, err := Read(filepath.Join(work, backup), u.Owner, 128<<20)
			if err != nil {
				return err
			}
			if SHA(saved) != previous {
				return Hold("untrusted rollback backup")
			}
			return replace(target, saved, 0o755)
		}
	}
	for i := len(Writers) - 1; i >= 0; i-- {
		w := Writers[i]
		attempt("stop "+w, func() error { _, err := u.S.Command("/usr/bin/systemctl", "stop", w); return err })
	}
	fenced := attempt("fence", func() error {
		for _, w := range Writers {
			if u.S.active(w) {
				return Hold("writer still live")
			}
		}
		return nil
	})
	if priority {
		attempt("home-priority rollback", func() error {
			b, err := Read(u.P.Broker, u.Owner, 128<<20)
			if err != nil {
				return err
			}
			if s := SHA(b); s != pl.Broker && s != pl.CurrentBroker {
				return Hold("foreign broker before priority rollback")
			}
			_, err = u.S.Command(u.P.Broker, "home-priority", "--rollback")
			return err
		})
	}
	if swapped && fenced {
		attempt("restore controller.previous", restore(u.P.Controller, "controller.previous", pl.Controller, pl.CurrentController))
		attempt("restore broker.previous", restore(u.P.Broker, "broker.previous", pl.Broker, pl.CurrentBroker))
		attempt("restore gate.previous", restore(u.P.Gate, "gate.previous", pl.GateSHA, pl.CurrentGateSHA))
		attempt("restore guarded.previous", restore(u.P.Guarded, "guarded.previous", pl.GuardedSHA, pl.CurrentGuardedSHA))
		attempt("restore broker resources", func() error { return u.S.restoreResources(u.P, work, u.Owner) })
		attempt("restore rollback reference", func() error {
			saved, err := Read(filepath.Join(work, "controller.prior-rollback"), u.Owner, 128<<20)
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			current, err := Read(u.P.RollbackReference(), u.Owner, 128<<20)
			if err != nil {
				return err
			}
			if SHA(current) != pl.CurrentController && !bytes.Equal(current, saved) {
				return Hold("rollback reference changed independently")
			}
			if !bytes.Equal(current, saved) {
				return replace(u.P.RollbackReference(), saved, 0o755)
			}
			return nil
		})
	}
	// Every start is independent: one failure must not strand the others.
	for _, s := range Services {
		attempt("start "+s, func() error { _, err := u.S.Command("/usr/bin/systemctl", "start", s); return err })
	}
	attempt("rollback health", func() error { return u.S.waitHealthy(pl.CurrentVersion) })
	attempt("rollback broker identity", func() error {
		if img, err := u.S.BrokerImage(); err != nil || SHA(img) != pl.CurrentBroker {
			return errors.New("rollback broker executable hash mismatch")
		}
		return nil
	})
	return errs
}

// Status is journal_status: the last immutable event against the installed files.
func (u Upgrader) Status() (Result, error) {
	pl, err := u.plan()
	if err != nil {
		return nil, err
	}
	return u.status(pl)
}

func (u Upgrader) status(pl Plan) (Result, error) {
	dir := filepath.Join(u.P.Audit(), pl.OperationID)
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		return Result{"state": "NOT_STARTED", "operation_id": pl.OperationID}, nil
	}
	if err := rootDir(u.P.Audit(), u.Owner); err != nil {
		return nil, err
	}
	if err := rootDir(dir, u.Owner); err != nil {
		return nil, err
	}
	names, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(names) == 0 || len(names) > 128 {
		return nil, Hold("unknown or oversized root recovery history")
	}
	sort.Strings(names)
	raw, err := Read(names[len(names)-1], u.Owner, 65536)
	if err != nil {
		return nil, err
	}
	var ev map[string]any
	if json.Unmarshal(raw, &ev) != nil || ev["schema"] != JournalSchema {
		return nil, Hold("corrupt immutable maintenance journal")
	}
	state, _ := ev["state"].(string)
	var observed []string
	for _, t := range []string{u.P.Controller, u.P.Broker, u.P.Gate, u.P.Guarded} {
		b, err := Read(t, u.Owner, 128<<20)
		if err != nil {
			return nil, err
		}
		observed = append(observed, SHA(b))
	}
	newPins := []string{pl.Controller, pl.Broker, pl.GateSHA, pl.GuardedSHA}
	oldPins := []string{pl.CurrentController, pl.CurrentBroker, pl.CurrentGateSHA, pl.CurrentGuardedSHA}
	eq := func(a, b []string) bool { return strings.Join(a, ",") == strings.Join(b, ",") }
	if state == "SUCCEEDED" && eq(observed, newPins) && u.S.resourcesHealthy() {
		res := Result{"state": "SUCCEEDED", "version": pl.Version, "operation_id": pl.OperationID}
		if b, err := Read(filepath.Join(dir, "retention-report"), u.Owner, 16384); err == nil {
			var c any
			if json.Unmarshal(b, &c) == nil {
				res["cleanup"] = c
			}
		}
		return res, nil
	}
	if state == "ROLLED_BACK" && eq(observed, oldPins) {
		return Result{"state": "ROLLED_BACK", "version": pl.CurrentVersion, "operation_id": pl.OperationID}, nil
	}
	return Result{"state": "UNKNOWN_HOLD", "last_phase": state, "observed_sha256": observed, "operation_id": pl.OperationID,
		"error": ev["error"], "traceback": ev["traceback"], "rollback_errors": ev["rollback_errors"],
		"next_action": "independent_root_reconcile_or_explicit_rollback"}, nil
}

// Rollback is explicit_rollback: return to the plan's current version after a
// journalled swap; expectedPrevious pins the immediate predecessor (cards).
func (u Upgrader) Rollback(expectedPrevious string) (Result, error) {
	if u.S.Euid() != u.Owner {
		return nil, errors.New("root operator required")
	}
	pl, err := u.plan()
	if err != nil {
		return nil, err
	}
	unlock, err := u.locks()
	if err != nil {
		return nil, err
	}
	defer unlock()
	st, err := u.status(pl)
	if err != nil {
		return nil, err
	}
	state := st["state"]
	if expectedPrevious != "" {
		parts := strings.Split(pl.Version, ".")
		patch, _ := strconv.Atoi(parts[2])
		if patch == 0 || parts[0]+"."+parts[1]+"."+strconv.Itoa(patch-1) != expectedPrevious || pl.CurrentVersion != expectedPrevious {
			return nil, Hold("card rollback plan does not pin the immediate predecessor")
		}
		if state != "SUCCEEDED" && state != "ROLLED_BACK" {
			return nil, Hold("card rollback requires a verified installed pair")
		}
	}
	if state == "ROLLED_BACK" {
		return st, nil
	}
	if state != "SUCCEEDED" && state != "UNKNOWN_HOLD" {
		return nil, Hold("cannot rollback before a journalled swap")
	}
	dir := filepath.Join(u.P.Audit(), pl.OperationID)
	for name, want := range map[string]string{"controller.previous": pl.CurrentController, "broker.previous": pl.CurrentBroker, "gate.previous": pl.CurrentGateSHA, "guarded.previous": pl.CurrentGuardedSHA} {
		b, err := Read(filepath.Join(dir, name), u.Owner, 128<<20)
		if err != nil || SHA(b) != want {
			return nil, Hold("rollback images do not match immutable pins")
		}
	}
	for target, allowed := range map[string][2]string{u.P.Controller: {pl.CurrentController, pl.Controller}, u.P.Broker: {pl.CurrentBroker, pl.Broker}} {
		b, err := Read(target, u.Owner, 128<<20)
		if err != nil || (SHA(b) != allowed[0] && SHA(b) != allowed[1]) {
			return nil, Hold("foreign installed binary")
		}
	}
	if err := u.S.requireIndependentTunnel(u.P); err != nil {
		return nil, err
	}
	if err := record(dir, "ROLLBACK_INTENT", nil); err != nil {
		return nil, err
	}
	errs := u.rollback(dir, pl, true, true)
	final := "ROLLED_BACK"
	if len(errs) > 0 {
		final = "ROLLBACK_FAILED"
	}
	_ = record(dir, final, map[string]any{"rollback_errors": errs, "rolled_back_to": pl.CurrentVersion})
	if len(errs) > 0 {
		return nil, fmt.Errorf("rollback status UNKNOWN; preserve evidence and inspect host: %v", errs)
	}
	return u.status(pl)
}

// heavyQueue prepares the shared heavy queue (setgid mcpshka).
func (u Upgrader) heavyQueue() error {
	if u.Queue != nil {
		return u.Queue(u.P.HeavyDir)
	}
	return prepareHeavyQueue(u.P.HeavyDir)
}
