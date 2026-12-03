package jobtools

import (
	"context"
	"errors"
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
		out.Next = "job still " + strings.ToLower(string(s.State)) + ": call job_wait job_id=" + id + " again in this same turn; nothing to report yet"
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
	return out, nil
}
