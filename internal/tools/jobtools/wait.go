package jobtools

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"mcpshka/internal/jobs"
	"mcpshka/internal/tools/processtools"
)

// Wait returns status and bounded output after completion or timeout.
func Wait(ctx context.Context, m *jobs.Manager, id string, seconds int) (processtools.JobWaitResult, error) {
	if seconds < 0 {
		return processtools.JobWaitResult{}, errors.New("timeout_seconds must not be negative")
	}
	s, err := m.WaitFor(ctx, id, time.Duration(min(seconds, int(jobs.MaxInlineWait/time.Second)))*time.Second)
	if err != nil {
		return processtools.JobWaitResult{}, err
	}
	out := processtools.JobWaitResult{}
	out.Status, err = processtools.JobStatusView(s, false)
	if err != nil {
		return out, err
	}
	if s.Active() {
		out.Waiting = waitingReason(s)
		out.Next = "job still " + strings.ToLower(string(s.State)) + ": call job_wait job_id=" + id + " again in this same turn"
		if out.Waiting != "" {
			out.Next += " (" + out.Waiting + ")"
		}
	}
	// Split the shared 2 KiB budget so stderr cannot hide stdout or vice versa.
	for _, stream := range []string{"stdout", "stderr"} {
		tail, err := m.Read(id, stream, -1024, 1024)
		if err != nil {
			return out, err
		}
		if stream == "stdout" {
			out.Stdout = strings.ToValidUTF8(tail.Text, "?")
		} else {
			out.Stderr = strings.ToValidUTF8(tail.Text, "?")
		}
	}
	if !s.Active() && s.ExitCode != nil && *s.ExitCode == 0 {
		if n := jobs.SkippedTests(out.Stdout + "\n" + out.Stderr); n > 0 {
			out.Skipped, out.TestVerdict = n, "PASS_WITH_SKIPS"
		}
	}
	return out, nil
}

// waitingReason says why a running job is silent: audit 07.12 waited 7 min on
// a bare "running" for a 1.4 s test that stood in the heavy queue.
func waitingReason(s jobs.Snapshot) string {
	if q := s.Queue; q != nil && q.State == "QUEUED" {
		msg := "in the heavy queue"
		if q.Position > 0 {
			msg += fmt.Sprintf(", position %d", q.Position)
		}
		if q.AheadCount > 0 {
			msg += fmt.Sprintf(", %d ahead", q.AheadCount)
		}
		if q.HeadLabel != "" {
			msg += fmt.Sprintf(", running now: %s for %d s", q.HeadLabel, q.HeadRunningSeconds)
		}
		if q.Reason != "" {
			msg += "; " + q.Reason
		}
		return msg + "; a short test of a light project may go with project_test local=true"
	}
	if s.External != nil && s.External.Runtime != "" {
		return "runs on external runtime " + s.External.Runtime + "; its output arrives when it finishes"
	}
	if s.QuietSeconds >= 120 {
		msg := fmt.Sprintf("no output for %d s", s.QuietSeconds)
		if p := s.Process; p != nil && p.LeaderState != "" {
			msg += fmt.Sprintf(", process state %s, cpu %d s", p.LeaderState, p.CPUSeconds)
		}
		return msg
	}
	return ""
}
