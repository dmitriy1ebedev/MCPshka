package effectreconcile

import (
	"context"
	"errors"
	"testing"

	"mcpshka/internal/failure"
	"mcpshka/internal/idempotency"
)

func TestObservedActions(t *testing.T) {
	for _, kind := range []string{"git-ref", "provider-create", "docker", "systemd", "ha-backup"} {
		for _, scenario := range []string{"present", "absent", "unavailable", "no-effect-not-proven"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				store := idempotency.New(t.TempDir())
				ctx := context.Background()
				calls := 0
				observe := func(_ context.Context, in Intent) (Observation, error) {
					switch scenario {
					case "present":
						return Observation{Output: map[string]string{"id": "observed"}, Proof: map[string]any{"source": kind}}, nil
					case "unavailable":
						return Observation{}, errors.New("observer unavailable")
					default:
						return Observation{Absent: true, Proof: map[string]any{"source": kind}}, nil
					}
				}
				run := func() (map[string]string, error) {
					return Run(ctx, store, "retry", "test", "retry", "owner", kind, func() (Target, string, error) {
						return Target{Kind: kind, Name: "target"}, "before", nil
					}, observe, func() (map[string]string, error) {
						calls++
						if scenario == "absent" || scenario == "unavailable" {
							return nil, failure.Rejected("NO_DISPATCH", "test", "backend confirmed there was no dispatch", nil)
						}
						return nil, errors.New("reply lost")
					})
				}
				result, err := run()
				v, ok := Probe(ctx, store, "retry", "test", "owner", observe)
				if !ok {
					t.Fatal("lost durable receipt")
				}
				switch scenario {
				case "present":
					if err != nil || calls != 1 || result["id"] != "observed" || v.Outcome != Succeeded {
						t.Fatalf("effect not recovered: calls=%d result=%v verdict=%+v error=%v", calls, result, v, err)
					}
				case "absent":
					if d := failure.Details(err); calls != 2 || d == nil || d.Code != "EFFECT_ABSENT" || v.Outcome != Failed || v.Proof["source"] != kind {
						t.Fatalf("bounded retry failed: calls=%d verdict=%+v error=%v", calls, v, err)
					}
					_, _ = run()
					if calls != 2 {
						t.Fatal("terminal receipt was retried")
					}
				case "unavailable", "no-effect-not-proven":

					d := failure.Details(err)
					if calls != 1 || v.Outcome != Unknown || v.RetryAllowed || d == nil || d.NextSafeAction.Tool != "mutation_probe" {
						t.Fatalf("unverified request repeated: calls=%d verdict=%+v error=%v", calls, v, err)
					}
				}
			})
		}
	}
}
