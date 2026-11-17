package forgeci

import (
	"context"
	"encoding/json"
	"errors"
	"mcpshka/internal/distributedci"
	"mcpshka/internal/gitprovider"
	"time"
)

func runDistributed(ctx context.Context, mode, commit string) ([]byte, int, error) {
	if mode != "plan" && mode != "publish" && mode != "status" {
		return nil, 2, errors.New("distributed mode must be plan, publish or status")
	}
	p, e := distributedci.LoadPlan(ctx, Root, commit)
	if e != nil {
		return nil, 2, e
	}
	if mode == "plan" {
		b, e := json.Marshal(p)
		return b, 0, e
	}
	r := distributedci.Drive(ctx, p, gitprovider.DistributedProviders(Root), time.Now(), mode == "publish")
	observeModule(ctx, &r)
	if e := distributedci.SaveMetrics(r); e != nil {
		return nil, 2, e
	}
	b, e := json.Marshal(distributedStatus(r))
	code := 0
	if r.State == "FAILED" || r.State == "HOLD" {
		code = 1
	}
	return b, code, e
}

func distributedStatus(r distributedci.Report) map[string]any {
	rows := make([]map[string]any, 0, len(r.Shards))
	for _, o := range r.Shards {
		rows = append(rows, map[string]any{"shard": o.Shard, "provider": o.Provider, "state": o.State, "seconds": o.Seconds, "run_id": o.RunID, "failed_packages": o.FailedPackages})
	}
	return map[string]any{"schema": r.Schema, "state": r.State, "commit": r.Plan.Commit, "source_tree": r.Plan.Tree, "snapshot": r.Plan.Snapshot, "plan_hash": r.Plan.Hash(), "shards": rows, "table": r.Table(), "trust": "UNTRUSTED"}
}
