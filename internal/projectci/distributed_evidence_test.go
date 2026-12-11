package projectci

import (
	"slices"
	"strings"
	"testing"

	"mcpshka/internal/distributedci"
)

func TestEvaluateDistributedEvidenceRequiresExactFullPass(t *testing.T) {
	plan, err := distributedci.NewPlan(
		strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40),
		[]string{"lane/a", "lane/b", "lane/c", "lane/d"}, nil, nil, 4,
	)
	if err != nil {
		t.Fatal(err)
	}
	full := distributedci.Report{Schema: distributedci.Schema, Plan: plan, State: "PASS"}
	for shard, packages := range plan.Shards {
		full.Shards = append(full.Shards, distributedci.Observation{
			Provider: "github", State: "PASS", Shard: shard, RunID: int64(shard + 1),
			Commit: plan.Commit, Tree: plan.Tree, Snapshot: plan.Snapshot, PlanHash: plan.Hash(), Packages: packages,
		})
	}
	tests := []struct {
		name   string
		mutate func(*distributedci.Report)
		want   string
	}{
		{name: "four shards on one private CI site", mutate: func(*distributedci.Report) {}, want: "PASS"},
		{name: "partial coverage", mutate: func(r *distributedci.Report) { r.Shards = r.Shards[:3] }, want: "FAIL"},
		{name: "another commit", mutate: func(r *distributedci.Report) { r.Shards[0].Commit = strings.Repeat("d", 40) }, want: "FAIL"},
		{name: "another tree", mutate: func(r *distributedci.Report) { r.Shards[0].Tree = strings.Repeat("d", 40) }, want: "FAIL"},
		{name: "another snapshot", mutate: func(r *distributedci.Report) { r.Shards[0].Snapshot = strings.Repeat("d", 40) }, want: "FAIL"},
		{name: "another plan hash", mutate: func(r *distributedci.Report) { r.Shards[0].PlanHash = strings.Repeat("d", 64) }, want: "FAIL"},
		{name: "wrong shard packages", mutate: func(r *distributedci.Report) { r.Shards[0].Packages = r.Shards[1].Packages }, want: "FAIL"},
		{name: "duplicate shard", mutate: func(r *distributedci.Report) { r.Shards[3] = r.Shards[2] }, want: "FAIL"},
		{name: "code failure", mutate: func(r *distributedci.Report) { r.State = "FAILED" }, want: "FAIL"},
		{name: "unverifiable", mutate: func(r *distributedci.Report) { r.State = "HOLD" }, want: "UNKNOWN"},
		{name: "queued", mutate: func(r *distributedci.Report) { r.State, r.Shards[3].State = "RUNNING", "QUEUED" }, want: "RUNNING"},
		{name: "not yet submitted", mutate: func(r *distributedci.Report) { r.State, r.Shards[3].State = "RUNNING", "PENDING" }, want: "MISSING"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			report := full
			report.Shards = slices.Clone(full.Shards)
			tc.mutate(&report)
			got, detail := evaluateDistributedEvidence("/root/repos/lane", plan, report)
			if got != tc.want {
				t.Fatalf("status = %s, want %s: %s", got, tc.want, detail)
			}
			if got != "PASS" && !strings.Contains(detail, "rejected") && !strings.Contains(detail, "provider=distributed") {
				t.Fatalf("missing distributed CI action: %s", detail)
			}
		})
	}
}
