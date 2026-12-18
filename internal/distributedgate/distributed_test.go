package distributedgate

import (
	"slices"
	"strings"
	"testing"

	"mcpshka/internal/distributedci"
)

func TestDistributedCompletionRunsOnlyMissingShards(t *testing.T) {
	p, err := distributedci.NewPlan(strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), []string{"m/a", "m/b", "m/c", "m/d"}, nil, nil, 4)
	if err != nil {
		t.Fatal(err)
	}
	pass := func(n int, provider string) distributedci.Observation {
		return distributedci.Observation{Provider: provider, Shard: n, Commit: p.Commit, Tree: p.Tree, Snapshot: p.Snapshot, PlanHash: p.Hash(), Packages: p.Shards[n], State: "PASS", RunID: 1}
	}
	for _, missing := range [][]int{{1}, {0, 1, 2, 3}} {
		r := distributedci.Report{Schema: distributedci.Schema, Plan: p, State: "MODULE_REQUIRED"}
		for n := range p.Shards {
			row := pass(n, distributedci.Sites[n])
			if slices.Contains(missing, n) {
				row = distributedci.Observation{Provider: "module", Shard: n, State: "REQUIRED"}
			}
			r.Shards = append(r.Shards, row)
		}
		var ran []int
		local := map[int]distributedci.Observation{}
		ok, err := completeShards(&r, local, func(n int) (distributedci.Observation, bool, error) {
			ran = append(ran, n)
			return pass(n, "module"), true, nil
		})
		if err != nil || !ok || !slices.Equal(ran, missing) {
			t.Fatalf("missing %v, ran %v, complete=%v: %v", missing, ran, ok, err)
		}
		r.State = "PASS"
		if err := r.Verify(p); err != nil {
			t.Fatal(err)
		}
	}
}
