package shipci

import (
	"context"
	"strconv"
	"testing"
)

func TestDistributedGateNeverSealsCodeFailure(t *testing.T) {
	for _, state := range []string{"PASS", "FAILED", "HOLD", "MODULE_REQUIRED", "RUNNING"} {
		g := Gate{Commit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Bucket: "1", Key: func(s string) string { return s }, Call: func(_ context.Context, tool string, args map[string]any) (map[string]any, error) {
			switch tool {
			case "forge_ci":
				if args["provider"] != "distributed" || args["mode"] != "publish" {
					t.Fatal(args)
				}
				return map[string]any{"id": "job"}, nil
			case "job_output":
				return map[string]any{"text": "{\"state\":\"" + state + "\"}"}, nil
			}
			return map[string]any{}, nil
		}}
		stage, _, _ := g.Distributed(context.Background())
		if (stage == "") != (state == "PASS" || state == "MODULE_REQUIRED") {
			t.Fatal(state, stage)
		}
	}
}

// 30.11: polls 20 s apart keep one publish job for 3 min, so a ~75 s job is
// awaited to its result instead of being replaced on every poll.
func TestDistributedPublishKeyHoldsAcrossPolls(t *testing.T) {
	keys := map[string]bool{}
	for b := 900; b < 909; b++ {
		g := Gate{Commit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Bucket: strconv.Itoa(b), Key: func(s string) string { return s }, Call: func(_ context.Context, tool string, args map[string]any) (map[string]any, error) {
			if tool == "forge_ci" {
				keys[args["idempotency_key"].(string)] = true
				return map[string]any{"id": "job"}, nil
			}
			return map[string]any{"text": "{\"state\":\"RUNNING\"}"}, nil
		}}
		g.Distributed(context.Background())
	}
	if len(keys) != 1 {
		t.Fatal("publish job replaced across polls:", keys)
	}
}
