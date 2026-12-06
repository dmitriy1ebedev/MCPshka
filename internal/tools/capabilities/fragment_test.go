package capabilities

import (
	"slices"
	"testing"
)

func TestNameFragment(t *testing.T) {
	names := []string{"ha_entity_update", "ha_state", "ha_states", "lease_recover", "project_lease_status", "project_lease_acquire", "project_lease_release", "project_lease_resume", "job_wait", "issue_create"}
	for goal, want := range map[string][]string{
		"ha_entity":     {"ha_entity_update"},
		"lease recover": {"lease_recover"},
		"ha_state":      {"ha_state", "ha_states"},
		"Issue create":  {"issue_create"},
		"project_lease": nil, // four candidates: too broad
		"job":           nil, // too short
		"как мне подождать задание сервера пожалуйста": nil,
	} {
		if got := NameFragment(goal, names); !slices.Equal(got, want) {
			t.Errorf("%q = %v, want %v", goal, got, want)
		}
	}
}
