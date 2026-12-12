package upgrader

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// RecoverySchema is separate from the original immutable upgrade journal.
const RecoverySchema = "mcpshka.paired-rollback-recovery/v1"

var recoveryUnit = regexp.MustCompile(`^mcpshka-release-apply-[a-z0-9-]{1,64}$`)

type recoveryReceipt struct {
	Schema     string `json:"schema"`
	Operation  string `json:"operation_id"`
	Version    string `json:"version"`
	Restored   string `json:"restored_version"`
	PlanSHA    string `json:"plan_sha256"`
	FailureSHA string `json:"failure_sha256"`
	Controller string `json:"controller_sha256"`
	Broker     string `json:"broker_sha256"`
	WorkerUnit string `json:"worker_unit"`
}

// ReconcileRollback confirms an already restored pair. It never stops a unit,
// replays the upgrade or rollback, or changes the original audit. The caller
// needs a separate, plan-bound root approval to execute this entrypoint.
func (u Upgrader) ReconcileRollback() (Result, error) {
	if u.S.Euid() != u.Owner || !hex64.MatchString(u.PlanSHA) {
		return nil, Hold("root and exact original manifest digest required")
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
	if pl.Schema != NativePlanSchema {
		return nil, Hold("only native paired releases can be reconciled")
	}
	ev, err := u.auditEvent(pl.OperationID)
	if err != nil || ev["state"] != "ROLLBACK_FAILED" {
		return nil, Hold("original failed rollback audit required")
	}
	// The receipt is bound to the exact failed event, not to an inferred state.
	dir := filepath.Join(u.P.Audit(), pl.OperationID)
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(names) == 0 || len(names) > 128 {
		return nil, Hold("ambiguous failed rollback journal")
	}
	// auditEvent sorts its names and checks the final event.
	failure, err := Read(names[len(names)-1], u.Owner, 65536)
	if err != nil {
		return nil, err
	}
	if err := rootDir(u.P.ReleaseReports, u.Owner); err != nil {
		return nil, err
	}
	report, err := Read(filepath.Join(u.P.ReleaseReports, pl.Version+".json"), u.Owner, 16384)
	if err != nil {
		return nil, err
	}
	var worker struct {
		Version   string `json:"version"`
		Operation string `json:"operation_id"`
		Unit      string `json:"unit"`
	}
	if json.Unmarshal(report, &worker) != nil || worker.Version != pl.Version ||
		worker.Operation != pl.OperationID || !recoveryUnit.MatchString(worker.Unit) {
		return nil, Hold("release worker report differs from original operation")
	}
	out, err := u.S.Command("/usr/bin/systemctl", "show", "--property=ActiveState,MainPID", worker.Unit)
	if err != nil || !workerStopped(out) {
		return nil, Hold("original release worker is not proven stopped")
	}
	for path, pin := range map[string]string{
		filepath.Join(dir, "controller.previous"): pl.CurrentController,
		filepath.Join(dir, "broker.previous"):     pl.CurrentBroker,
		u.P.Controller:                            pl.CurrentController,
		u.P.Broker:                                pl.CurrentBroker,
	} {
		raw, err := Read(path, u.Owner, 128<<20)
		if err != nil || SHA(raw) != pin {
			return nil, Hold("restored pair or immutable backup differs from plan")
		}
	}
	if err := u.recoveredResources(dir); err != nil {
		return nil, err
	}
	// The prior rollback reference, if present, must also be restored.
	prior, err := Read(filepath.Join(dir, "controller.prior-rollback"), u.Owner, 128<<20)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err == nil {
		current, e := Read(u.P.RollbackReference(), u.Owner, 128<<20)
		if e != nil || !bytes.Equal(prior, current) {
			return nil, Hold("prior rollback reference was not restored")
		}
	}
	if !u.S.allActive(Services) || u.S.Health(pl.CurrentVersion) != nil {
		return nil, Hold("restored controller or tunnel is not ready")
	}
	if image, err := u.S.BrokerImage(); err != nil || SHA(image) != pl.CurrentBroker {
		return nil, Hold("running broker differs from restored image")
	}
	if u.S.ControllerImage == nil {
		return nil, Hold("running controller identity probe unavailable")
	}
	if image, err := u.S.ControllerImage(); err != nil || SHA(image) != pl.CurrentController {
		return nil, Hold("running controller differs from restored image")
	}
	receipt := recoveryReceipt{RecoverySchema, pl.OperationID, pl.Version, pl.CurrentVersion,
		u.PlanSHA, SHA(failure), pl.CurrentController, pl.CurrentBroker, worker.Unit}
	raw, _ := json.Marshal(receipt)
	receipts := filepath.Join(u.P.ReleaseReports, "rollback-recovery")
	if err := os.Mkdir(receipts, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	if err := rootDir(receipts, u.Owner); err != nil {
		return nil, err
	}
	path := filepath.Join(receipts, pl.OperationID+".json")
	if existing, err := Read(path, u.Owner, 4096); err == nil {
		if !bytes.Equal(existing, raw) {
			return nil, Hold("different recovery receipt already exists")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	} else if err := create(path, raw); err != nil {
		return nil, err
	}
	// Keep the exact plan beside the receipt: the hardened root broker that
	// reads status cannot see /root, and the copy is hash-checked below.
	if err := u.savePlanCopy(pl.OperationID, pl.Version); err != nil {
		return nil, err
	}
	return Result{"state": "RECOVERED", "operation_id": pl.OperationID,
		"version": pl.CurrentVersion, "receipt_sha256": SHA(raw), "original_state": "ROLLBACK_FAILED"}, nil
}

// savePlanCopy keeps the exact plan beside the recovery receipt. The hardened
// root broker that reads release status cannot see /root, so verification
// needs a root-owned copy; the receipt's plan_sha256 still pins it.
func (u Upgrader) savePlanCopy(operation, version string) error {
	raw, err := Read(u.P.PlanFile(version), u.Owner, 16384)
	if err != nil {
		return err
	}
	if SHA(raw) != u.PlanSHA {
		return Hold("plan changed before its recovery copy was saved")
	}
	path := filepath.Join(u.P.ReleaseReports, "rollback-recovery", operation+".plan.json")
	if existing, err := Read(path, u.Owner, 16384); err == nil {
		if !bytes.Equal(existing, raw) {
			return Hold("different recovery plan copy already exists")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return create(path, raw)
}

func (u Upgrader) recoveredResources(dir string) error {
	prior, priorErr := Read(filepath.Join(dir, "broker.resources.previous"), u.Owner, 4096)
	absent, absentErr := Read(filepath.Join(dir, "broker.resources.absent"), u.Owner, 4096)
	if (priorErr == nil) == (absentErr == nil) {
		return Hold("ambiguous broker resources backup")
	}
	if priorErr == nil {
		if !errors.Is(absentErr, os.ErrNotExist) {
			return Hold("ambiguous broker resources backup")
		}
		current, err := Read(u.P.BrokerResources, u.Owner, 4096)
		if err != nil || !bytes.Equal(prior, current) {
			return Hold("broker resources were not restored")
		}
		return nil
	}
	if !errors.Is(priorErr, os.ErrNotExist) || string(absent) != "absent" {
		return Hold("untrusted absent resources marker")
	}
	if _, err := os.Lstat(u.P.BrokerResources); !errors.Is(err, os.ErrNotExist) {
		return Hold("broker resources unexpectedly present")
	}
	return nil
}

func workerStopped(raw []byte) bool {
	fields := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" || fields[k] != "" {
			return false
		}
		fields[k] = v
	}
	return len(fields) == 2 && fields["MainPID"] == "0" &&
		(fields["ActiveState"] == "inactive" || fields["ActiveState"] == "failed")
}
