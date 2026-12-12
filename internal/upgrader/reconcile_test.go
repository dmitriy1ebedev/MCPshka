package upgrader

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func failedRecoveryFixture(t *testing.T) (Upgrader, *fakeHost, Plan, string) {
	t.Helper()
	u, f, pl := setup(t)
	seenCandidate := false
	u.S.Health = func(version string) error {
		if version == pl.Version {
			seenCandidate = true
		}
		if seenCandidate {
			return Hold("test readiness failure")
		}
		return nil
	}
	if _, err := u.Run(false); err == nil {
		t.Fatal("expected original ROLLBACK_FAILED")
	}
	ev, err := u.auditEvent(pl.OperationID)
	if err != nil || ev["state"] != "ROLLBACK_FAILED" {
		t.Fatalf("original journal: %v %v", ev, err)
	}
	names, err := filepath.Glob(filepath.Join(u.P.Audit(), pl.OperationID, "*.json"))
	if err != nil || len(names) == 0 {
		t.Fatal(err)
	}
	failure, err := os.ReadFile(names[len(names)-1])
	if err != nil {
		t.Fatal(err)
	}
	report, _ := json.Marshal(map[string]string{
		"version": pl.Version, "operation_id": pl.OperationID,
		"unit": "mcpshka-release-apply-02716", "state": "HOLD",
	})
	if err := os.WriteFile(filepath.Join(u.P.ReleaseReports, pl.Version+".json"), report, 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := os.ReadFile(u.P.PlanFile(pl.Version))
	if err != nil {
		t.Fatal(err)
	}
	u.PlanSHA = SHA(plan)
	u.S.Health = func(string) error { return nil }
	return u, f, pl, SHA(failure)
}

func TestReconcileRollbackSeparateReceiptAndNoReplay(t *testing.T) {
	u, f, pl, original := failedRecoveryFixture(t)
	got, err := u.ReconcileRollback()
	if err != nil || got["state"] != "RECOVERED" || got["original_state"] != "ROLLBACK_FAILED" {
		t.Fatalf("reconcile: %v %v", got, err)
	}
	if got["version"] != pl.CurrentVersion {
		t.Fatal(got)
	}
	receipt := filepath.Join(u.P.ReleaseReports, "rollback-recovery", pl.OperationID+".json")
	b, err := Read(receipt, u.Owner, 4096)
	if err != nil {
		t.Fatal(err)
	}
	var saved recoveryReceipt
	if json.Unmarshal(b, &saved) != nil || saved.FailureSHA != original || saved.PlanSHA != u.PlanSHA ||
		saved.Controller != pl.CurrentController || saved.Broker != pl.CurrentBroker {
		t.Fatalf("unbound receipt: %s", b)
	}
	ev, err := u.auditEvent(pl.OperationID)
	if err != nil || ev["state"] != "ROLLBACK_FAILED" {
		t.Fatalf("original audit changed: %v %v", ev, err)
	}
	names, err := filepath.Glob(filepath.Join(u.P.Audit(), pl.OperationID, "*.json"))
	if err != nil || len(names) == 0 {
		t.Fatalf("missing original audit: %v", err)
	}
	failure, err := Read(names[len(names)-1], u.Owner, 65536)
	if err != nil {
		t.Fatal(err)
	}
	unit := saved.WorkerUnit
	restored, receiptSHA := u.P.VerifiedRecovery(u.Owner, pl.Version, pl.OperationID, unit, failure)
	if restored != pl.CurrentVersion || receiptSHA != SHA(b) {
		t.Fatalf("verified recovery = %q, %q", restored, receiptSHA)
	}
	if restored, _ := u.P.VerifiedRecovery(u.Owner, pl.Version, pl.OperationID, unit, []byte("another audit")); restored != "" {
		t.Fatal("accepted receipt against a different audit")
	}
	before := len(f.calls)
	replayed, err := u.ReconcileRollback()
	if err != nil || replayed["receipt_sha256"] != SHA(b) {
		t.Fatalf("same receipt: %v %v", replayed, err)
	}
	for _, call := range f.calls[before:] {
		if strings.Contains(call, " stop ") || strings.Contains(call, " start ") ||
			strings.Contains(call, "home-priority") || strings.Contains(call, "daemon-reload") {
			t.Fatalf("reconciliation mutated a service: %q", call)
		}
	}
}

func TestReconcileRollbackRefusesIncompleteProof(t *testing.T) {
	for _, tc := range []struct {
		name string
		bad  func(*Upgrader, *fakeHost, Plan)
	}{
		{"wrong manifest", func(u *Upgrader, _ *fakeHost, _ Plan) { u.PlanSHA = strings.Repeat("0", 64) }},
		{"running worker", func(u *Upgrader, _ *fakeHost, _ Plan) {
			old := u.S.Command
			u.S.Command = func(args ...string) ([]byte, error) {
				if len(args) == 4 && args[2] == "--property=ActiveState,MainPID" {
					return []byte("ActiveState=active\nMainPID=123\n"), nil
				}
				return old(args...)
			}
		}},
		{"bad backup", func(u *Upgrader, _ *fakeHost, pl Plan) {
			os.WriteFile(filepath.Join(u.P.Audit(), pl.OperationID, "broker.previous"), []byte("foreign"), 0600)
		}},
		{"bad installed image", func(u *Upgrader, _ *fakeHost, _ Plan) {
			os.WriteFile(u.P.Broker, []byte("foreign"), 0755)
		}},
		{"failed health", func(u *Upgrader, _ *fakeHost, _ Plan) {
			u.S.Health = func(string) error { return Hold("not ready") }
		}},
		{"running broker mismatch", func(u *Upgrader, _ *fakeHost, _ Plan) {
			u.S.BrokerImage = func() ([]byte, error) { return []byte("foreign"), nil }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, f, pl, _ := failedRecoveryFixture(t)
			tc.bad(&u, f, pl)
			if got, err := u.ReconcileRollback(); err == nil {
				t.Fatalf("accepted incomplete recovery: %v", got)
			}
			if _, err := os.Stat(filepath.Join(u.P.ReleaseReports, "rollback-recovery", pl.OperationID+".json")); !os.IsNotExist(err) {
				t.Fatalf("receipt created despite failure: %v", err)
			}
		})
	}
}

func TestWorkerStoppedStrict(t *testing.T) {
	for _, raw := range []string{"", "ActiveState=active\nMainPID=0", "ActiveState=inactive\nMainPID=1",
		"ActiveState=inactive\nMainPID=0\nMainPID=0", "MainPID=0\nActiveState=unknown"} {
		if workerStopped([]byte(raw)) {
			t.Fatalf("accepted %q", raw)
		}
	}
}

func TestVerifiedRecoverySurvivesHiddenRoot(t *testing.T) {
	u, _, pl, _ := failedRecoveryFixture(t)
	if _, err := u.ReconcileRollback(); err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(u.P.ReleaseReports, "rollback-recovery", pl.OperationID+".json")
	b, err := Read(receipt, u.Owner, 4096)
	if err != nil {
		t.Fatal(err)
	}
	var saved recoveryReceipt
	if json.Unmarshal(b, &saved) != nil {
		t.Fatal("unreadable receipt")
	}
	names, err := filepath.Glob(filepath.Join(u.P.Audit(), pl.OperationID, "*.json"))
	if err != nil || len(names) == 0 {
		t.Fatal(err)
	}
	failure, err := Read(names[len(names)-1], u.Owner, 65536)
	if err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(u.P.ReleaseReports, "rollback-recovery", pl.OperationID+".plan.json")
	if _, err := Read(copyPath, u.Owner, 16384); err != nil {
		t.Fatal("recovery receipt has no plan copy")
	}
	if err := u.P.ArchivePlans(u.Owner); err != nil {
		t.Fatal(err)
	}
	// The hardened root broker cannot see /root at all.
	if err := os.Remove(u.P.PlanFile(pl.Version)); err != nil {
		t.Fatal(err)
	}
	restored, sha := u.P.VerifiedRecovery(u.Owner, pl.Version, pl.OperationID, saved.WorkerUnit, failure)
	if restored != pl.CurrentVersion || sha != SHA(b) {
		t.Fatalf("receipt plan copy rejected: %q %q", restored, sha)
	}
	if err := os.Remove(copyPath); err != nil {
		t.Fatal(err)
	}
	if restored, _ := u.P.VerifiedRecovery(u.Owner, pl.Version, pl.OperationID, saved.WorkerUnit, failure); restored != pl.CurrentVersion {
		t.Fatal("archived plan rejected")
	}
	if err := os.Remove(u.P.PlanArchive(pl.Version)); err != nil {
		t.Fatal(err)
	}
	if restored, _ := u.P.VerifiedRecovery(u.Owner, pl.Version, pl.OperationID, saved.WorkerUnit, failure); restored != "" {
		t.Fatal("accepted a receipt without its plan")
	}
}
