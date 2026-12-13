package toolcontract

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"mcpshka/internal/failure"
	"mcpshka/internal/idempotency"
)

func TestPendingApprovedPrepareFindsOriginalTaskWithoutReplay(t *testing.T) {
	const retryKey = "tg-version-1212"
	const taskID = "b2dd21de06d4d603e07059dafc90889c"
	for _, tc := range []struct {
		name, outcome string
		ev            Evidence
		err           error
	}{
		{"approval created", "approved_task_observed", Evidence{State: "observed", Snapshot: map[string]any{"id": taskID, "state": "AWAITING_FACE_ID"}}, nil},
		{"worker already finished", "approved_task_observed", Evidence{State: "observed", Snapshot: map[string]any{"id": taskID, "state": "DONE"}}, nil},
		{"inspector timeout before task", "UNKNOWN", Evidence{}, errors.New("private upstream error")},
		{"misbound task", "UNKNOWN", Evidence{State: "observed", Snapshot: map[string]any{"id": "wrong", "state": "DONE"}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := idempotency.New(t.TempDir())
			sum := sha256.Sum256([]byte("owner-bound-receipt"))
			if _, err := s.Begin("contract:"+hex.EncodeToString(sum[:]), "contract/approved_task_prepare", "exact-plan"); err != nil {
				t.Fatal(err)
			}
			calls := 0
			out, err := ProbeMutation(ctx, s, MutationProbeInput{Tool: "approved_task_prepare", Key: retryKey}, ProbeOptions{
				ReceiptKey: "owner-bound-receipt",
				Observe: func(_ context.Context, args map[string]any) (Evidence, error) {
					calls++
					if args["id"] != taskID {
						t.Fatalf("not original task ID: %v", args)
					}
					return tc.ev, tc.err
				},
			})
			if err != nil || calls != 1 || out["outcome"] != tc.outcome || out["retry_allowed"] != false {
				t.Fatalf("unexpected recovery: calls=%d out=%v err=%v", calls, out, err)
			}
			next, ok := out["next_safe_action"].(failure.Action)
			if !ok || next.Tool != "admin" || next.Arguments["action"] != "status" || next.Arguments["id"] != taskID {
				t.Fatalf("missing canonical read-only continuation: %v", out)
			}
			raw, _ := json.Marshal(out)
			if strings.Contains(string(raw), "private upstream error") {
				t.Fatal("leaked upstream error")
			}
		})
	}
}
