package mcpserver

import (
	"context"

	"mcpshka/internal/jobs"
	"mcpshka/internal/offbox"
	"mcpshka/internal/project"
)

// offboxTest: a targeted Go test goes off H96 first (internal/offbox).
func offboxTest(ctx context.Context, plan *project.TestPlan, packages []string, timeout int, local func() (jobs.Snapshot, error)) (jobs.Snapshot, bool) {
	s, why, ok := offbox.Default.Route(ctx, plan.Root, packages, timeout, local)
	plan.Reason += why
	return s, ok
}
