package toolcontract

import (
	"testing"
)

func TestContractRejectsMissingSafetyFields(t *testing.T) {
	good := mutationContract{Probe: "state_status", Recovery: "job_cancel", Key: "idempotency_key", OutputLimit: 131072, BeforeAfter: true}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"probe", "recovery", "key", "output", "evidence"} {
		c := good
		switch field {
		case "probe":
			c.Probe = ""
		case "recovery":
			c.Recovery = ""
		case "key":
			c.Key = ""
		case "output":
			c.OutputLimit = 0
		case "evidence":
			c.BeforeAfter = false
		}
		if c.Validate() == nil {
			t.Fatalf("accepted missing %s", field)
		}
	}
}
func TestAllMutationContractsValidate(t *testing.T) {
	for name, c := range Contracts {
		if err := c.Validate(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, ok := Contracts["new_unreviewed_tool"]; ok {
		t.Fatal("unexpected contract")
	}
}

func TestLeaseRecoveryContractsReplayOnlyJournaledMutations(t *testing.T) {
	for _, name := range []string{"project_lease_resume", "project_lease_admin_recover", "project_lease_admin_stale_release"} {
		c, ok := Contracts[name]
		if !ok || !c.ReplayPending {
			t.Fatal("journaled recovery cannot reconcile lost reply", name)
		}
	}
}
