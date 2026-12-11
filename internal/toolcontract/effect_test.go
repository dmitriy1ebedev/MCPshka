package toolcontract

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mcpshka/internal/idempotency"
	"testing"

	"mcpshka/internal/failure"
	"mcpshka/internal/jobs"
)

func TestJobReceiptRequiresPublicationProofAndPipelineExport(t *testing.T) {
	for _, tc := range []struct {
		tool, state, handlerState string
		exit                      float64
		want, action              string
	}{
		{"opencore_publish", "done", "", 0, "SUCCEEDED", "job_status"},
		{"opencore_publish", "failed", "", 1, "FAILED", "job_status"},
		{"opencore_publish", "failed", "", float64(jobs.PublicationUnknownExit), "UNKNOWN", "job_output"},
		{"project_pipeline", "done", "RUNNING", 0, "FINALIZING", "project_pipeline"},
		{"project_pipeline", "done", "PASS", 0, "SUCCEEDED", "job_status"},
		{"project_pipeline", "timed_out", "RUNNING", 124, "FAILED", "job_status"},
	} {
		out := map[string]any{}
		ev := Evidence{Probe: "job_status", Snapshot: map[string]any{"state": tc.state, "exit_code": tc.exit}}
		jobOutcome(tc.tool, out, ev, map[string]any{"job_id": "pinned-id"}, map[string]any{"state": tc.handlerState}, nil)
		action, _ := out["next_safe_action"].(failure.Action)
		if out["outcome"] != tc.want || action.Tool != tc.action {
			t.Fatalf("%s %s: %v", tc.tool, tc.state, out)
		}
	}
}

func TestLegacyHABackupTimeoutNeverAuthorizesReplay(t *testing.T) {
	store := idempotency.New(t.TempDir())
	const tool, key = "ha_service_call", "backup-key"
	digest := sha256.Sum256([]byte(key))
	if _, err := store.Begin("contract:"+hex.EncodeToString(digest[:]), "contract/"+tool, "outer"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Begin(key, tool, "inner"); err != nil {
		t.Fatal(err)
	}
	if err := store.Fail(key, tool, "inner", errors.New("net/http: timeout awaiting response headers")); err != nil {
		t.Fatal(err)
	}
	out, err := ProbeMutation(t.Context(), store, MutationProbeInput{Tool: tool, Key: key}, ProbeOptions{
		ReceiptKey: key, HandlerUnknown: func(error) bool { return false },
	})
	next, _ := out["next_safe_action"].(failure.Action)
	if err != nil || out["outcome"] != "UNKNOWN" || out["retry_allowed"] != false || next.Tool != "mutation_probe" {
		t.Fatalf("legacy ambiguous backup was marked safe to replay: %v %v", out, err)
	}
}
