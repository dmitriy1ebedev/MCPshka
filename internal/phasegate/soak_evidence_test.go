package phasegate

import (
	"strings"
	"testing"
	"time"

	"mcpshka/internal/jobs"
)

func TestContinuousEvidenceRejectsUnboundReceipts(t *testing.T) {
	const project = "/root/repos/go2rtc"
	head := strings.Repeat("a", 40)
	at := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	base := jobs.Receipt{ID: "proof", Workdir: project, StartedAt: at, FinishedAt: at.Add(time.Hour)}
	changed := func(apply func(*jobs.Receipt)) jobs.Receipt {
		r := base
		apply(&r)
		return r
	}
	for _, tc := range []struct {
		name        string
		job         jobs.Receipt
		minimum     int64
		wantProblem bool
	}{
		{"normal job from project", base, 3600, false},
		{"missing start", changed(func(r *jobs.Receipt) { r.StartedAt = time.Time{} }), 3600, true},
		{"missing finish", changed(func(r *jobs.Receipt) { r.FinishedAt = time.Time{} }), 3600, true},
		{"relative alias", changed(func(r *jobs.Receipt) { r.Workdir = "go2rtc" }), 3600, true},
		{"foreign same basename", changed(func(r *jobs.Receipt) { r.Workdir = "/somewhere/else/go2rtc" }), 3600, true},
		{"shorter than requested", base, 86400, true},
		{"long receipt with no source pin", changed(func(r *jobs.Receipt) { r.FinishedAt = at.Add(24 * time.Hour) }), 86400, true},
		{"long receipt from a different SHA", changed(func(r *jobs.Receipt) { r.FinishedAt = at.Add(24 * time.Hour); r.Commit = strings.Repeat("b", 40) }), 86400, true},
		{"synthetic source-bound long receipt", changed(func(r *jobs.Receipt) { r.FinishedAt = at.Add(24 * time.Hour); r.Commit = head }), 86400, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			problem := durationEvidenceProblem(tc.job, project, head, tc.minimum)
			if (problem != "") != tc.wantProblem {
				t.Fatalf("problem = %q, want problem %v", problem, tc.wantProblem)
			}
		})
	}
}
