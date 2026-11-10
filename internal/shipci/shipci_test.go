package shipci

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// fake answers forge_ci with a job whose output is the reply for provider/mode.
func fake(replies map[string]map[string]any, calls *[]string) Gate {
	var last string
	return Gate{Commit: strings.Repeat("a", 40), Key: func(s string) string { return s }, Bucket: "1",
		Call: func(_ context.Context, tool string, args map[string]any) (map[string]any, error) {
			switch tool {
			case "forge_ci":
				last = args["provider"].(string) + "/" + args["mode"].(string)
				*calls = append(*calls, last)
				return map[string]any{"id": "j"}, nil
			case "job_output":
				raw, _ := json.Marshal(replies[last])
				return map[string]any{"stdout": string(raw)}, nil
			}
			return map[string]any{}, nil
		}}
}

func TestAutoPicksFirstPassingSite(t *testing.T) {
	var calls []string
	ev, stage, _, _ := fake(map[string]map[string]any{"gitverse/status": {"state": "observed_pass"}}, &calls).Auto(context.Background())
	if ev != "gitverse" || stage != "" || strings.Contains(strings.Join(calls, ","), "github") {
		t.Fatalf("healthy GitVerse: %q %q %v", ev, stage, calls)
	}
	calls = nil
	envFail := map[string]any{"state": "HOLD", "runs": []any{1}, "failure": map[string]any{"failure_class": "ENV_FAILURE"}}
	ev, stage, _, _ = fake(map[string]map[string]any{"gitverse/status": envFail, "github/status": {"state": "observed_pass"}}, &calls).Auto(context.Background())
	if ev != "ci" || stage != "" || !strings.Contains(strings.Join(calls, ","), "gitverse/rerun") {
		t.Fatalf("GitVerse site down → rerun + GitHub: %q %q %v", ev, stage, calls)
	}
	calls = nil
	ev, stage, _, _ = fake(map[string]map[string]any{"gitverse/status": envFail, "github/status": {"state": "running"}}, &calls).Auto(context.Background())
	if ev != "" || stage != "CI_FALLBACK" {
		t.Fatalf("waiting on fallback: %q %q", ev, stage)
	}
}

func TestAutoStopsOnCodeFailure(t *testing.T) {
	var calls []string
	codeFail := map[string]any{"state": "HOLD", "runs": []any{1}, "failure": map[string]any{"failure_class": "TEST_FAILURE"}}
	ev, stage, _, _ := fake(map[string]map[string]any{"gitverse/status": codeFail}, &calls).Auto(context.Background())
	if ev != "" || stage != "CI_FAILED" || strings.Contains(strings.Join(calls, ","), "github") || strings.Contains(strings.Join(calls, ","), "rerun") {
		t.Fatalf("code failure must stop without fallback: %q %q %v", ev, stage, calls)
	}
}

func TestLeaseHeldIsItsOwnStage(t *testing.T) {
	var calls []string
	g := Gate{Commit: strings.Repeat("a", 40), Key: func(s string) string { return s }, Bucket: "1",
		Call: func(_ context.Context, tool string, args map[string]any) (map[string]any, error) {
			calls = append(calls, tool+":"+args["provider"].(string))
			return nil, errors.New("forge_ci: [OWNER_BUSY] interactive or legacy project lease held: HOLD")
		}}
	ev, stage, _, next := g.Auto(context.Background())
	if ev != "" || stage != "LEASE_HELD" || !strings.Contains(next, "project_lease_release") || strings.Contains(strings.Join(calls, ","), "github") {
		t.Fatalf("held lease: %q %q %q %v", ev, stage, next, calls)
	}
}
