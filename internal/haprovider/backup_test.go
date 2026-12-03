package haprovider

import "testing"

func TestBackupInventoryRequiresExactCompletedLocalCopy(t *testing.T) {
	const matching = `{"backup_id":"slug123","name":"operation","homeassistant_included":true,"database_included":true,"agents":{"backup.local":{"size":54353920}}}`
	for _, tc := range []struct {
		name, raw                  string
		found, absent, unavailable bool
	}{
		{"completed", `{"state":"idle","backups":[` + matching + `]}`, true, false, false},
		{"idle without backup", `{"state":"idle","backups":[]}`, false, true, false},
		{"still creating", `{"state":"create_backup","backups":[]}`, false, false, false},
		{"local inventory error", `{"state":"idle","backups":[],"agent_errors":{"backup.local":"offline"}}`, false, false, true},
		{"ambiguous", `{"state":"idle","backups":[` + matching + "," + matching + `]}`, false, false, true},
		{"invalid", `{}`, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proof, absent, err := inspectBackup([]byte(tc.raw), "operation")
			if (proof.ID != "") != tc.found || absent != tc.absent || (err != nil) != tc.unavailable {
				t.Fatalf("proof=%+v absent=%v error=%v", proof, absent, err)
			}
		})
	}
}
