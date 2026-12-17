package upgrader

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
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
	PlanSHA string
	// Owner is the uid every privileged file must belong to (0 outside tests).
	Owner int
	// Queue prepares the shared heavy queue; nil is production.
	Queue func(dir string) error
	// Preflight rechecks fixed deployment fences under both locks.
	Preflight func() error
}

// Result is the JSON the helper prints.
type Result map[string]any

func (u Upgrader) plan() (Plan, error) {
	if !VersionRE.MatchString(u.Version) {
		return Plan{}, errors.New("invalid version")
	}
	raw, err := Read(u.P.PlanFile(u.Version), u.Owner, 16384)
	if err != nil {
		return Plan{}, err
	}
	if u.PlanSHA != "" && SHA(raw) != u.PlanSHA {
		return Plan{}, Hold("manifest digest changed")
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
		if cand[i], err = Read(path, u.Owner, 128<<20); err != nil {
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

// CheckReserve protects the host reserve before writing candidates or backups.
func CheckReserve(dir string, extra int64) error {
	var fs syscall.Statfs_t
	if err := syscall.Statfs(dir, &fs); err != nil {
		return err
	}
	free, total := int64(fs.Bavail)*int64(fs.Frsize), int64(fs.Blocks)*int64(fs.Frsize)
	if free < max(3<<30, total/10)+extra {
		return Hold("insufficient rollback disk reserve")
	}
	return nil
}

// Run checks or installs the sealed release under both deployment locks.
func (u Upgrader) Run(checkOnly bool) (Result, error) {
	if u.S.Euid() != u.Owner {
		return nil, errors.New("independent human root authorization required")
	}
	if err := rootDir(u.P.Root, u.Owner); err != nil {
		return nil, err
	}
	for _, dir := range []string{u.P.Root, filepath.Dir(u.P.Controller), filepath.Dir(u.P.Broker)} {
		if err := CheckReserve(dir, 512<<20); err != nil {
			return nil, err
		}
	}
	unlock, err := u.locks()
	if err != nil {
		return nil, err
	}
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()
	if u.Preflight != nil {
		if err := u.Preflight(); err != nil {
			return nil, err
		}
	}
	pl, err := u.plan()
	if err != nil {
		return nil, err
	}
	if pl.Schema != NativePlanSchema {
		return nil, Hold("legacy manifest is only supported for status and rollback")
	}
	cand, old, err := u.images(pl)
	if err != nil {
		return nil, err
	}
	if !u.S.allActive(Services) {
		return nil, errors.New("critical service not running")
	}
	// An active service can still have a failed startup probe. Do not stop
	// writers unless the version we would restore is demonstrably ready.
	if err := u.S.Health(pl.CurrentVersion); err != nil {
		return nil, Hold("current release readiness is not confirmed; restore it before applying a new release")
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
		func() error { return u.P.backupResources(work, u.Owner) },
		func() error { return record(work, "BACKED_UP", nil) },
		func() error {
			again, _, err := u.images(pl)
			if err != nil || !bytes.Equal(again[0], cand[0]) || !bytes.Equal(again[1], cand[1]) {
				return errors.New("candidate changed since backup")
			}
			return nil
		},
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
		}{{u.P.Broker, cand[1]}, {u.P.Controller, cand[0]}} {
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
		for target, want := range map[string]string{u.P.Broker: pl.Broker, u.P.Controller: pl.Controller} {
			if b, err := Read(target, u.Owner, 128<<20); err != nil || SHA(b) != want {
				return nil, errors.New("installed controller/broker checksum mismatch")
			}
		}
		if err := replace(u.P.RollbackReference(), old[0], 0o755); err != nil {
			return nil, err
		}
		return u.verifyInstalled(pl)
	}()
	if err == nil {
		if err = record(work, "SUCCEEDED", map[string]any{"smoke_checks": checks}); err == nil {
			unlock()
			unlock = nil
			cleanup := u.retainRelease(work)
			u.S.scheduleCleanup(u.P.Broker)
			return Result{"state": "SUCCEEDED", "version": pl.Version, "operation_id": pl.OperationID, "cleanup": cleanup, "smoke_checks": checks}, nil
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
	if journalErr := record(work, state, failure); journalErr != nil {
		return nil, fmt.Errorf("rollback UNKNOWN; could not record completion: %w", errors.Join(err, journalErr))
	}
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
		if pl.Schema == PlanSchema {
			attempt("restore gate.previous", restore(u.P.Gate, "gate.previous", pl.GateSHA, pl.CurrentGateSHA))
			attempt("restore guarded.previous", restore(u.P.Guarded, "guarded.previous", pl.GuardedSHA, pl.CurrentGuardedSHA))
		}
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

func (u Upgrader) retainRelease(work string) map[string]any {
	bin := map[string]any{"state": "HELD", "deleted": nil, "deleted_bytes": nil, "next_action": "inspect_release_journal"}
	raw, err := u.S.Command(u.P.Broker, "release-cleanup-worker", "apply")
	var report map[string]any
	if json.Unmarshal(raw, &report) == nil {
		if deleted, ok := report["deleted"].(float64); ok && deleted >= 0 {
			if size, ok := report["deleted_bytes"].(float64); ok && size >= 0 {
				bin = report
				if err != nil {
					bin["state"] = "HELD"
				}
			}
		}
	}
	cleanup := map[string]any{"dry_run": false, "bin": bin}
	raw, _ = json.Marshal(cleanup)
	if err := create(filepath.Join(work, "retention-report"), raw); err != nil {
		cleanup["audit"] = "UNAVAILABLE"
	}
	return cleanup
}

func (u Upgrader) auditEvent(operation string) (map[string]any, error) {
	if !hex32.MatchString(operation) {
		return nil, Hold("invalid audit operation")
	}
	dir := filepath.Join(u.P.Audit(), operation)
	if _, err := os.Lstat(dir); err != nil {
		return nil, err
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
	return ev, nil
}

// VerifyCompleted checks the immutable journal without opening a plan in the staging checkout.
func (u Upgrader) VerifyCompleted(operation string) error {
	ev, err := u.auditEvent(operation)
	if err != nil || ev["state"] != "SUCCEEDED" {
		return Hold("deployment journal does not prove success")
	}
	return nil
}

func (u Upgrader) status(pl Plan) (Result, error) {
	ev, err := u.auditEvent(pl.OperationID)
	if os.IsNotExist(err) {
		return Result{"state": "NOT_STARTED", "operation_id": pl.OperationID}, nil
	}
	if err != nil {
		return nil, err
	}
	state, _ := ev["state"].(string)
	dir := filepath.Join(u.P.Audit(), pl.OperationID)
	var observed []string
	targets := []string{u.P.Controller, u.P.Broker}
	newPins := []string{pl.Controller, pl.Broker}
	oldPins := []string{pl.CurrentController, pl.CurrentBroker}
	if pl.Schema == PlanSchema {
		targets = append(targets, u.P.Gate, u.P.Guarded)
		newPins = append(newPins, pl.GateSHA, pl.GuardedSHA)
		oldPins = append(oldPins, pl.CurrentGateSHA, pl.CurrentGuardedSHA)
	}
	for _, t := range targets {
		b, err := Read(t, u.Owner, 128<<20)
		if err != nil {
			return nil, err
		}
		observed = append(observed, SHA(b))
	}
	if state == "SUCCEEDED" && slices.Equal(observed, newPins) && u.S.resourcesHealthy() {
		res := Result{"state": "SUCCEEDED", "version": pl.Version, "operation_id": pl.OperationID}
		if b, err := Read(filepath.Join(dir, "retention-report"), u.Owner, 16384); err == nil {
			var c any
			if json.Unmarshal(b, &c) == nil {
				res["cleanup"] = c
			}
		}
		return res, nil
	}
	if state == "ROLLED_BACK" && slices.Equal(observed, oldPins) {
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
	unlock, err := u.locks()
	if err != nil {
		return nil, err
	}
	defer unlock()
	pl, err := u.plan()
	if err != nil {
		return nil, err
	}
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
	backups := map[string]string{"controller.previous": pl.CurrentController, "broker.previous": pl.CurrentBroker}
	if pl.Schema == PlanSchema {
		backups["gate.previous"], backups["guarded.previous"] = pl.CurrentGateSHA, pl.CurrentGuardedSHA
	}
	for name, want := range backups {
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
	if err := record(dir, final, map[string]any{"rollback_errors": errs, "rolled_back_to": pl.CurrentVersion}); err != nil {
		return nil, fmt.Errorf("rollback UNKNOWN; could not record completion: %w", err)
	}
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
