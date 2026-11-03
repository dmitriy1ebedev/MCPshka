package mcpserver

import "testing"

// MCP-041/044: one call turns an owner task into an ordered plan with the
// Face ID cost; an impossible step is MISSING, not silently dropped.
func TestTaskPlanBuildsOrderedPlanWithFaceIDCost(t *testing.T) {
	c := catalogClient(t, nil)
	r := catalogCall(t, c, "task_plan", map[string]any{"goal": "покажи логи службы, затем перезапусти контейнер; закажи пиццу на дом"})
	steps, _ := r["steps"].([]any)
	if len(steps) != 3 || r["state"] != "PARTIAL" {
		t.Fatalf("plan: %v", r)
	}
	first := steps[0].(map[string]any)
	if first["tool"] != "service_logs" || first["verify"] == nil {
		t.Fatalf("first step: %v", first)
	}
	if steps[1].(map[string]any)["tool"] != "docker_restart" {
		t.Fatalf("second step: %v", steps[1])
	}
	if last := steps[2].(map[string]any); last["missing"] != true || last["fallback"] == nil {
		t.Fatalf("pizza must be missing: %v", last)
	}
	if n, _ := r["face_id_prompts"].(float64); n > 1 {
		t.Fatalf("everyday chain costs %v Face ID prompts", n)
	}
}
