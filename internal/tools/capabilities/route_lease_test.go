package capabilities

import (
	"strings"
	"testing"
)

func TestCardWorkOrderWorkflowRoute(t *testing.T) {
	got, _ := WorkflowRouteForGoal("готовь код на закрытие MCP-123")
	if len(got) != 1 || got[0] != "card_next" {
		t.Fatalf("unexpected route: %v", got)
	}
}

func TestOwnerPhraseResetLockRoutesToStaleRelease(t *testing.T) {
	for _, goal := range []string{"сбрось блокировку mcpshka", "сними блокировку lane", "lease занят", "сбрось лиз diag"} {
		got, how := WorkflowRouteForGoal(goal)
		if strings.Join(got, ",") != "project_lease_admin_stale_preview,project_lease_status,admin_session_prepare,admin_session_begin,project_lease_admin_stale_release,project_lease_admin_force_reset" || !strings.Contains(how, "last line") {
			t.Fatalf("%q -> %v", goal, got)
		}
	}
	for _, goal := range []string{"продли face id", "Face ID истёк", "продли фейс айди"} {
		if got, _ := WorkflowRouteForGoal(strings.ToLower(goal)); len(got) == 0 || got[0] != "admin_session_prepare" {
			t.Fatalf("%q -> %v", goal, got)
		}
	}
	if got, _ := WorkflowRouteForGoal("блокировка экрана"); len(got) != 0 {
		t.Fatalf("unrelated phrase routed: %v", got)
	}
}
