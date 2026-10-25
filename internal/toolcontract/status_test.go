package toolcontract

import (
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectlease"
	"testing"
)

func TestLeaseRecoveryStatusNeverInfersOwnerDeathFromEmptyJobs(t *testing.T) {
	held := projectlease.Status{Held: true, ProjectRoot: "/repo", Owner: "legacy"}
	out := LeaseRecoveryStatus(held, jobs.ProjectActivity{})
	if out.Reclaimable || len(out.RecoveryBlockers) < 4 {
		t.Fatalf("unverified owner became reclaimable: %+v", out)
	}
	out = LeaseRecoveryStatus(held, jobs.ProjectActivity{Count: 1, UnknownCount: 1})
	if out.Reclaimable || out.RecoveryBlockers[len(out.RecoveryBlockers)-1] != "project_jobs_pending" {
		t.Fatalf("unknown job was ignored: %+v", out)
	}
	out = LeaseRecoveryStatus(projectlease.Status{ProjectRoot: "/repo"}, jobs.ProjectActivity{})
	if len(out.RecoveryBlockers) != 0 {
		t.Fatalf("absent lease needs no recovery: %+v", out)
	}
}
