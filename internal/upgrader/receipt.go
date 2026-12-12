package upgrader

import (
	"encoding/json"
	"path/filepath"
)

// VerifiedRecovery reads a root-owned receipt for the exact failed operation.
// The receipt attests a past recovery, independent of the currently installed pair.
func (p Paths) VerifiedRecovery(owner int, version, operation, unit string, failure []byte) (restored, receiptSHA string) {
	if !VersionRE.MatchString(version) || !hex32.MatchString(operation) || !recoveryUnit.MatchString(unit) {
		return "", ""
	}
	dir := filepath.Join(p.ReleaseReports, "rollback-recovery")
	if rootDir(p.ReleaseReports, owner) != nil || rootDir(dir, owner) != nil {
		return "", ""
	}
	raw, err := Read(filepath.Join(dir, operation+".json"), owner, 4096)
	if err != nil {
		return "", ""
	}
	var receipt recoveryReceipt
	var fields map[string]json.RawMessage
	if strictObject(raw, &fields) != nil || len(fields) != 9 || json.Unmarshal(raw, &receipt) != nil {
		return "", ""
	}
	manifest, err := Read(p.PlanFile(version), owner, 16384)
	if err != nil {
		return "", ""
	}
	plan, err := p.ParsePlan(manifest)
	if err != nil || plan.Schema != NativePlanSchema || plan.Version != version || plan.OperationID != operation {
		return "", ""
	}
	expected := recoveryReceipt{RecoverySchema, operation, version, plan.CurrentVersion,
		SHA(manifest), SHA(failure), plan.CurrentController, plan.CurrentBroker, unit}
	if receipt != expected {
		return "", ""
	}
	return plan.CurrentVersion, SHA(raw)
}
