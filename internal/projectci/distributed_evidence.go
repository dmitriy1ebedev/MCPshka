package projectci

import (
	"context"
	"fmt"
	"slices"
	"time"

	"mcpshka/internal/distributedci"
	"mcpshka/internal/gitprovider"
	"mcpshka/internal/policy"
	"mcpshka/internal/projectprofile"
)

func usesDistributedCI(root string) bool {
	profile := projectprofile.New(policy.Default()).CIFor(root)
	return profile != nil && profile.Provider == "distributed" && profile.ExternalOnly
}

func distributedProjectEvidence(root, head string) (string, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
	defer cancel()

	plan, err := distributedci.LoadPlan(ctx, root, head)
	if err != nil {
		return "UNKNOWN", "could not load the committed distributed CI plan: " + err.Error()
	}
	providers := gitprovider.DistributedProviders(canonicalMirrorRoot(root), plan)
	// Observe the configured sites without dispatching jobs, quarantining
	// providers, or treating a downloaded build artifact as test evidence.
	report := distributedci.Drive(ctx, plan, providers, time.Now(), false)
	return evaluateDistributedEvidence(root, plan, report)
}

func evaluateDistributedEvidence(root string, plan distributedci.Plan, report distributedci.Report) (string, string) {
	ci := "forge_ci provider=distributed path=" + root + " commit=" + plan.Commit
	switch report.State {
	case "PASS":
		if err := report.Verify(plan); err != nil {
			return "FAIL", "distributed CI evidence rejected: " + err.Error()
		}
		return "PASS", fmt.Sprintf("distributed CI: %d/%d verified shards passed on %s", len(report.Shards), len(plan.Shards), plan.Commit[:12])
	case "FAILED":
		return "FAIL", "distributed CI reported failing tests; next: " + ci + " mode=status"
	case "HOLD":
		return "UNKNOWN", "distributed CI observations could not be verified; next: " + ci + " mode=status"
	case "RUNNING":
		if slices.ContainsFunc(report.Shards, func(shard distributedci.Observation) bool {
			return shard.State == "RUNNING" || shard.State == "QUEUED"
		}) {
			return "RUNNING", "distributed CI is running; next: " + ci + " mode=wait, then job_wait until done"
		}
	}
	return "MISSING", "distributed CI has no verified full pass; next: " + ci + " mode=publish, then mode=wait and job_wait"
}
