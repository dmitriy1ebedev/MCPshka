package toolcontract

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"mcpshka/internal/idempotency"
)

func TestMutationReceiptExposesOnlySafeHandles(t *testing.T) {
	store := idempotency.New(t.TempDir())
	sum := sha256.Sum256([]byte("receipt-key"))
	key := "contract:" + hex.EncodeToString(sum[:])
	if _, err := store.Begin(key, "contract/fs_write", "fingerprint"); err != nil {
		t.Fatal(err)
	}
	receipt := Receipt[map[string]any]{Output: map[string]any{"id": "safe-id", "lease_token": "secret-token", "contents": "secret-bytes", "job": map[string]any{"id": "safe-job"}}, Before: Evidence{State: "observed"}, After: Evidence{State: "observed"}}
	if err := store.Complete(key, "contract/fs_write", "fingerprint", receipt); err != nil {
		t.Fatal(err)
	}
	out, err := ProbeMutation(context.Background(), store, MutationProbeInput{Tool: "fs_write", Key: "receipt-key"}, ProbeOptions{ReceiptKey: "receipt-key"})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(out)
	if strings.Contains(string(raw), "secret-") || out["outcome"] != "handler_completed" || out["retry_allowed"] != false {
		t.Fatalf("unsafe receipt: %s", raw)
	}
	handles, ok := out["handles"].(map[string]any)
	if !ok || len(handles) != 2 || handles["id"] != "safe-id" || handles["job_id"] != "safe-job" {
		t.Fatalf("lost handles: %s", raw)
	}
}
