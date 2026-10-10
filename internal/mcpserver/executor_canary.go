package mcpserver

import (
	"context"
	"errors"
	"mcpshka/internal/brokerclient"
	"mcpshka/internal/jobs"
	"regexp"
	"strings"
)

var executorCanaryID = regexp.MustCompile("^[0-9a-f]{32}$")

// executorCanaryCompat operates only on a root-prepared synthetic runtime
// fixture. It cannot prepare a permit, transfer a project lease or select code.
func executorCanaryCompat(ctx context.Context, m *jobs.Manager, in ExecStartInput) (jobs.Snapshot, error) {
	if len(in.Args) != 4 || len(in.Env) != 0 || in.ApprovalToken != "" || in.PlanHash != "" || strings.TrimSpace(in.IdempotencyKey) == "" {
		return jobs.Snapshot{}, errors.New("executor-canary requires action, permit, launch, retry key and no overrides")
	}
	action := in.Args[1]
	if action != "launch" && action != "status" && action != "canary-fence" {
		return jobs.Snapshot{}, errors.New("unsupported synthetic executor action")
	}
	if !executorCanaryID.MatchString(in.Args[2]) || !executorCanaryID.MatchString(in.Args[3]) {
		return jobs.Snapshot{}, errors.New("invalid synthetic executor identities")
	}
	if _, e := m.Policy().CheckWorkdir(in.Workdir); e != nil {
		return jobs.Snapshot{}, e
	}
	out, e := brokerclient.Run(ctx, "executor", action, in.Args[2], in.Args[3])
	if e != nil {
		return jobs.Snapshot{}, e
	}
	return m.StoreReceipt("mcpshka", []string{"executor-canary", action, in.Args[2], in.Args[3]}, in.Workdir, string(out))
}
