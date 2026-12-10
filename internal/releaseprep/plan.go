package releaseprep

import "encoding/json"

const (
	PlanSchema       = "mcpshka.release-plan/v3"
	legacyPairedPlan = "mcpshka.release-plan/v2"
)

// Plan binds both images, the installed pair, and the CI or sealed local receipt.
type Plan struct {
	Schema            string `json:"schema"`
	Version           string `json:"version"`
	CurrentVersion    string `json:"current_version"`
	SourceDigest      string `json:"source_digest"`
	Tree              string `json:"source_tree"`
	CIRun             int64  `json:"ci_run"`
	Controller        string `json:"candidate_sha256"`
	Broker            string `json:"broker_sha256"`
	CurrentController string `json:"current_sha256"`
	CurrentBroker     string `json:"current_broker_sha256"`
	ReceiptSHA        string `json:"ci_receipt_sha256"`
	LegacyHelper      string `json:"helper_sha256,omitempty"`
}

func ParsePlan(raw []byte) (Plan, error) {
	var p Plan
	if err := strict(raw, &p); err != nil {
		return p, err
	}
	required := "schema version current_version source_digest source_tree ci_run candidate_sha256 broker_sha256 current_sha256 current_broker_sha256 ci_receipt_sha256"
	switch p.Schema {
	case legacyPairedPlan:
		required += " helper_sha256"
		if !digest(p.LegacyHelper, 64) {
			return p, invalid("invalid legacy helper pin")
		}
	case PlanSchema:
	default:
		return p, invalid("a paired release plan is required")
	}
	fields, err := exactFields(raw, required, "")
	if err != nil || string(fields["ci_run"]) == "null" || p.CIRun < 0 ||
		!versionPattern.MatchString(p.Version) || !versionPattern.MatchString(p.CurrentVersion) || p.Version == p.CurrentVersion || !digest(p.Tree, 40) {
		return p, invalid("invalid release plan field or transition")
	}
	for _, pin := range []string{p.SourceDigest, p.Controller, p.Broker, p.CurrentController, p.CurrentBroker, p.ReceiptSHA} {
		if !digest(pin, 64) {
			return p, invalid("invalid release plan pin")
		}
	}
	return p, nil
}

// ValidateReceipt binds the provenance to the exact plan. Local evidence also
// needs verification against the root executor before a deployment.
func (p Plan) ValidateReceipt(raw []byte) (string, LocalReceipt, error) {
	var local LocalReceipt
	if sum(raw) != p.ReceiptSHA {
		return "", local, invalid("release receipt hash differs")
	}
	if p.CIRun == 0 {
		local, err := ParseLocalReceipt(raw)
		if err != nil || local.Tree != p.Tree || local.SourceDigest != p.SourceDigest ||
			local.BinarySHA != p.Controller || local.BrokerSHA != p.Broker {
			return "", local, invalid("local release receipt differs from plan")
		}
		return local.SourceSHA, local, nil
	}
	var ci receipt
	if strict(raw, &ci) != nil {
		return "", local, invalid("invalid CI receipt")
	}
	const required = "schema provider repository run_id source_sha head_sha tree source_digest conclusion suites artifact_id artifact_archive_sha256 binary_sha256 broker_binary_sha256"
	if _, err := exactFields(raw, required, ""); err != nil || ci.Schema != "mcpshka.operator-verified-ci/v2" ||
		ci.Provider != "github" || ci.Repository != "dmitriy1ebedev/mcpshka" || ci.RunID != p.CIRun ||
		ci.Tree != p.Tree || ci.SourceDigest != p.SourceDigest || ci.BinarySHA != p.Controller || ci.BrokerSHA != p.Broker ||
		ci.Conclusion != "success" || ci.ArtifactID <= 0 || !digest(ci.ArchiveSHA, 64) ||
		!digest(ci.SourceSHA, 40) || !digest(ci.HeadSHA, 40) || len(ci.Suites) != 5 {
		return "", local, invalid("CI gates, source or artifact mismatch")
	}
	for _, s := range []string{"release", "race", "fuzz", "build", "release-arm64"} {
		if ci.Suites[s] != "success" {
			return "", local, invalid("CI test evidence incomplete")
		}
	}
	return ci.SourceSHA, local, nil
}

// CanonicalDigest matches the sorted JSON used by historical signed approvals.
func (p Plan) CanonicalDigest() string {
	raw := canonical(p)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(raw, &fields)
	return sum(canonical(fields))
}
