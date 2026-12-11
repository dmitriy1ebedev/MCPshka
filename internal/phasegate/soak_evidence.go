package phasegate

import (
	"fmt"
	"path/filepath"
	"strings"

	"mcpshka/internal/jobs"
)

// durationEvidenceProblem checks the scope and recorded interval of a single
// terminal receipt. It does not increase native job limits or admit runners.
func durationEvidenceProblem(job jobs.Receipt, root, head string, minimum int64) string {
	workdir, project := filepath.Clean(job.Workdir), filepath.Clean(root)
	if !filepath.IsAbs(workdir) || !filepath.IsAbs(project) ||
		(workdir != project && !strings.HasPrefix(workdir, project+string(filepath.Separator))) {
		return "duration evidence job " + job.ID + " ran outside the pinned project"
	}
	if job.StartedAt.IsZero() || job.FinishedAt.IsZero() || !job.FinishedAt.After(job.StartedAt) {
		return "duration evidence job " + job.ID + " has no valid recorded interval"
	}
	if ran := int64(job.FinishedAt.Sub(job.StartedAt).Seconds()); ran < minimum {
		return fmt.Sprintf("evidence job %s ran %ds, criterion needs ≥%ds", job.ID, ran, minimum)
	}
	if (minimum > int64(jobs.MaxJobTimeout.Seconds()) || job.Commit != "") &&
		(head == "" || job.Commit != head) {
		return "duration evidence job " + job.ID + " does not prove the pinned project commit"
	}
	return ""
}
