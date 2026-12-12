package shipci

import (
	"context"
	"fmt"
	"strconv"

	"mcpshka/internal/distributedci"
)

// DistributedPreflight only reads and audits source. It cannot dispatch a
// provider job or write a protected ref.
func (g Gate) DistributedPreflight(ctx context.Context) (stage, detail, next string) {
	st, err := g.Observe(ctx, "distributed", "plan", g.Key("distributed-plan:"+slot(g.Bucket)))
	if stage, detail, next, ok := leaseHeld(err); ok {
		return stage, detail, next
	}
	if err != nil {
		return "CI_OBSERVING", err.Error(), again
	}
	if Str(st, "commit") != g.Commit {
		return "CI_HOLD", "CI export preflight commit could not be verified", again
	}
	if Str(st, "state") == "HOLD" && Str(st, "code") == "DISTRIBUTED_EXPORT_POLICY_REFUSED" && Str(st, "detail") != "" {
		return "CI_EXPORT_REJECTED", Str(st, "detail"), "fix the audited source and submit the corrected commit"
	}
	if Str(st, "state") != "" || Str(st, "export_digest") == "" {
		return "CI_HOLD", holdDetail(st), again
	}
	return "", "", ""
}

func (g Gate) Distributed(ctx context.Context) (stage, detail, next string) {
	st, e := g.Observe(ctx, "distributed", "publish", g.Key("distributed:"+slot(g.Bucket)))
	if stage, detail, next, ok := leaseHeld(e); ok {
		return stage, detail, next
	}
	if e != nil {
		return "CI_OBSERVING", e.Error(), again
	}
	switch Str(st, "state") {
	case "PASS", "MODULE_REQUIRED":
		return "", "", ""
	case "FAILED":
		detail := Str(st, "detail")
		if detail == "" {
			detail = fmt.Sprint(st["shards"])
		}
		return "FAILED", distributedci.FailureLine(detail), "fix failing package on its reported provider, commit, then retry"
	case "HOLD":
		return "CI_HOLD", holdDetail(st), "inspect the provider observation"
	default:
		// A shard no platform takes runs on H96 now, beside the platforms:
		// the preparation drives both (01.12: it waited ~20 min for them).
		if moduleRequired(st["shards"]) {
			return "", "", ""
		}
		return "CI_RUNNING", Str(st, "table"), again
	}
}

func moduleRequired(shards any) bool {
	list, _ := shards.([]any)
	for _, s := range list {
		if m, ok := s.(map[string]any); ok && Str(m, "state") == "REQUIRED" {
			return true
		}
	}
	return false
}

// slot holds one publish job across polls for 3 min (nine 20 s buckets). A
// publish (snapshot audit + four sites) takes ~75 s; a fresh key per poll
// started a new job each time and the 40 s wait never saw a result, so
// 0.19.8 sat at CI_OBSERVING with every shard green (30.11).
func slot(bucket string) string {
	n, err := strconv.ParseInt(bucket, 10, 64)
	if err != nil {
		return bucket
	}
	return "s" + strconv.FormatInt(n/9, 10)
}

func holdDetail(st map[string]any) string {
	if detail := Str(st, "detail"); detail != "" {
		return detail
	}
	return "distributed snapshot or shard identity could not be verified"
}
