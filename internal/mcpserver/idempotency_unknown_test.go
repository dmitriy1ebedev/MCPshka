package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/idempotency"
)

type testUnknownOutcome struct{}

func (testUnknownOutcome) Error() string        { return "unknown" }
func (testUnknownOutcome) UnknownOutcome() bool { return true }

func TestRunIdempotentKeepsUnknownOutcomePending(t *testing.T) {
	store := idempotency.New(t.TempDir())
	key := "unknown-key"
	_, err := runIdempotent(store, key, "network_stage_apply", struct{ Plan string }{"plan-a"}, func() (string, error) {
		return "", testUnknownOutcome{}
	})
	if err == nil {
		t.Fatal("expected unknown outcome error")
	}
	status, err := store.Lookup(key)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != idempotency.Pending {
		t.Fatalf("state=%s want pending", status.State)
	}
	_, err = runIdempotent(store, key, "network_stage_apply", struct{ Plan string }{"plan-a"}, func() (string, error) {
		return "replayed", nil
	})
	if err == nil || !strings.Contains(err.Error(), "PENDING") {
		t.Fatalf("pending unknown outcome was replayed or misclassified: %v", err)
	}
}

func TestMutationProbeMissingAndPendingNeverAuthorizeRetry(t *testing.T) {
	for _, pending := range []bool{false, true} {
		t.Run(map[bool]string{false: "missing", true: "pending"}[pending], func(t *testing.T) {
			m, _, _ := yieldFixture(t)
			client := uploadClient(t, m, "holder", "operator")
			if pending {
				sum := sha256.Sum256([]byte("probe-only"))
				s := idempotency.NewWithDatabase(t.TempDir(), m.Database())
				if _, err := s.Begin("contract:"+hex.EncodeToString(sum[:]), "contract/fs_patch", "pinned"); err != nil {
					t.Fatal(err)
				}
			}
			before, err := m.Database().List("idempotency/")
			if err != nil {
				t.Fatal(err)
			}
			result, err := client.CallTool(context.Background(), &mcp.CallToolParams{
				Name: "mutation_probe", Arguments: MutationProbeInput{Tool: "fs_patch", Key: "probe-only"},
			})
			if err != nil || result.IsError {
				t.Fatalf("probe: %+v %v", result, err)
			}
			raw, _ := json.Marshal(result.StructuredContent)
			var out map[string]any
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
			want := "not_found"
			if pending {
				want = "UNKNOWN"
			}
			if out["outcome"] != want || out["retry_allowed"] != false {
				t.Fatalf("unsafe probe: %s", raw)
			}
			after, err := m.Database().List("idempotency/")
			if err != nil || !slices.Equal(before, after) {
				t.Fatalf("probe changed durable receipts: %v", err)
			}
		})
	}
}
