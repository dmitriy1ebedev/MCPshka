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

func TestGitVersePlatformCancellationIsNotCodeFailure(t *testing.T) {
	var calls []string
	g := fake(map[string]map[string]any{
		"gitverse/status": {
			"state":     "HOLD",
			"diagnosis": map[string]any{"code": "CI_PLATFORM_CANCELLED"},
			"runs":      []any{map[string]any{"status": "cancelled"}},
		},
	}, &calls)
	stage, detail, _, providerFailure := g.GitVerse(context.Background())
	if stage != "CI_FAILED" || !providerFailure || !strings.Contains(detail, "cancelled") {
		t.Fatalf("cancelled GitVerse run is a provider failure, not CI_RUNNING or source test failure: %q %q %v %v", stage, detail, providerFailure, calls)
	}
}

func TestLeaseHeldIsItsOwnStage(t *testing.T) {
	var calls []string
	g := Gate{Commit: strings.Repeat("a", 40), Key: func(s string) string { return s }, Bucket: "1",
		Call: func(_ context.Context, tool string, args map[string]any) (map[string]any, error) {
			calls = append(calls, tool+":"+args["provider"].(string))
			return nil, errors.New("forge_ci: [OWNER_BUSY] interactive or legacy project lease held: HOLD")
		}}
	stage, _, next := g.Distributed(context.Background())
	if stage != "LEASE_HELD" || !strings.Contains(next, "project_lease_release") || strings.Contains(strings.Join(calls, ","), "github") {
		t.Fatalf("held lease: %q %q %v", stage, next, calls)
	}
}

func TestGitHubAccountBlockIsNotACodeFailure(t *testing.T) {
	var calls []string
	blocked := map[string]any{"state": "observed_fail", "diagnosis": map[string]any{"code": "CI_ACCOUNT_BLOCKED"}}
	stage, _, next := fake(map[string]map[string]any{"github/status": blocked}, &calls).GitHub(context.Background())
	if stage != "CI_ACCOUNT_BLOCKED" || !strings.Contains(next, "evidence=module") {
		t.Fatalf("account block: %q %q", stage, next)
	}
	stage, _, _ = fake(map[string]map[string]any{"github/status": {"state": "observed_fail"}}, &calls).GitHub(context.Background())
	if stage != "CI_FAILED" {
		t.Fatalf("code failure: %q", stage)
	}
}

// Three cancellations in a row stop republish/rerun and file one card.
func TestGitVerseStuckStopsRetries(t *testing.T) {
	var calls []string
	c := map[string]any{"status": "cancelled"}
	g := fake(map[string]map[string]any{
		"gitverse/status": {"state": "HOLD", "diagnosis": map[string]any{"code": "CI_PLATFORM_CANCELLED"}, "runs": []any{c, c, c}},
		"github/status":   {"state": "observed_pass"},
	}, &calls)
	stage, _, _, env := g.GitVerse(context.Background())
	if stage != "CI_STUCK" || env {
		t.Fatalf("stage %q env %v", stage, env)
	}
}
