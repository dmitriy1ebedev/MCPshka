package capabilities

import "testing"

func TestOwnerPhraseResetLockRoutesToStaleRelease(t *testing.T) {
	for _, goal := range []string{"сбрось блокировку mcpshka", "сними блокировку lane", "lease занят"} {
		got, how := WorkflowRouteForGoal(goal)
		if len(got) == 0 || got[0] != "project_lease_admin_stale_preview" || how == "" {
			t.Fatalf("%q -> %v", goal, got)
		}
	}
	if got, _ := WorkflowRouteForGoal("блокировка экрана"); len(got) != 0 {
		t.Fatalf("unrelated phrase routed: %v", got)
	}
}
