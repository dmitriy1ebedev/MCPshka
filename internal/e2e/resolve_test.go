package e2e

import "testing"

// R5 (BATTLE_TEST_REPORT 03.12, MCP-306): цели с именем существующего
// инструмента и лишними словами давали CAPABILITY_MISSING — ИИ решал, что
// инструмента нет, и останавливался или шёл в обход.
func TestE2EResolveNamedToolInGoal(t *testing.T) {
	s := newStand(t)
	cs := s.connect()
	defer cs.Close()
	for goal, want := range map[string]string{
		"project_worktree create branch":                      "project_worktree",
		"agent_task start codex task":                         "agent_task",
		"запусти project_test на ветке":                       "project_test",
		"восстанови занятый lease через project_lease_status": "project_lease_status",
		"ship":               "ship",
		"job_wait":           "job_wait",
		"fs_read":            "fs_read",
		"worktree":           "project_worktree",
		"project context":    "project_context",
		"ect_test":           "project_test",
		"ob_wait":            "job_wait",
		"lease status":       "project_lease_status",
		"provider_push":      "git_provider_push",
		"git_push":           "git_provider_push",
		"найти файл":         "fs_find",
		"контекст проекта":   "project_context",
		"ночной режим":       "roadmap_run",
		"ожидание задания":   "job_wait",
		"статус интеграции":  "ship",
		"влить ветку в main": "ship",
	} {
		var r struct {
			Code       string `json:"code"`
			Candidates []struct {
				Name string `json:"name"`
			} `json:"candidates"`
		}
		if _, e := call(t, cs, "tool_resolve", map[string]any{"goal": goal, "compact": true}, &r); e != "" {
			t.Fatalf("%q: %s", goal, e)
		}
		if len(r.Candidates) == 0 || r.Candidates[0].Name != want {
			t.Fatalf("%q -> %s %+v, want %s first", goal, r.Code, r.Candidates, want)
		}
	}
}
