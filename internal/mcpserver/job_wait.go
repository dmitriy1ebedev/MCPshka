package mcpserver

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"mcpshka/internal/jobs"
)

type JobStatusInput struct {
	JobID   string `json:"job_id" jsonschema:"Job identifier returned by exec_start."`
	Verbose bool   `json:"verbose,omitempty" jsonschema:"Return all internal status fields, including defaults."`
}

type JobWaitInput struct {
	JobID          string `json:"job_id" jsonschema:"Job identifier returned by exec_start."`
	TimeoutSeconds int    `json:"timeout_seconds,omitempty" jsonschema:"Wait budget in seconds; any value is accepted and capped at 45 s, zero returns immediately. Repeat while running."`
}

type JobWaitResult struct {
	Status map[string]any `json:"status"`
	Stdout string         `json:"stdout,omitempty"`
	Stderr string         `json:"stderr,omitempty"`
}

func jobStatusView(s jobs.Snapshot, verbose bool) (map[string]any, error) {
	out, err := object(s)
	if err != nil {
		return nil, err
	}
	if verbose {
		return out, nil
	}
	delete(out, "boot_id")
	delete(out, "start_ticks")
	for key, value := range map[string]time.Time{"started_at": s.StartedAt, "finished_at": s.FinishedAt, "last_output_at": s.LastOutputAt, "reconciled_at": s.ReconciledAt} {
		if value.IsZero() {
			delete(out, key)
		}
	}
	for key, value := range map[string]int64{
		"timeout_seconds":        int64(jobs.DefaultJobTimeout / time.Second),
		"output_limit_bytes":     jobs.DefaultJobOutputLimit,
		"memory_limit_bytes":     jobs.DefaultMemoryLimit,
		"cpu_time_limit_seconds": int64(jobs.DefaultCPUTimeLimit / time.Second),
		"process_limit":          jobs.DefaultProcessLimit,
		"cpu_quota_percent":      jobs.DefaultCPUQuotaPercent,
	} {
		if out[key] == float64(value) {
			delete(out, key)
		}
	}
	return out, nil
}

// maxJobWaitSeconds keeps one job_wait inside common client call timeouts.
const maxJobWaitSeconds = 45

func waitJob(ctx context.Context, m *jobs.Manager, id string, seconds int) (JobWaitResult, error) {
	// An oversized wait is clamped, not refused: the refusal looked like a
	// blocker to clients waiting on a long test (MCP-117).
	if seconds < 0 {
		return JobWaitResult{}, errors.New("timeout_seconds must not be negative")
	}
	// MCP clients abort a call at about 60 s (Claude Code timed out at 60,
	// 90 and 120 on 01.11), losing the answer; a shorter wait just repolls.
	if seconds > maxJobWaitSeconds {
		seconds = maxJobWaitSeconds
	}
	if err := ctx.Err(); err != nil {
		return JobWaitResult{}, err
	}
	s, err := m.Get(id)
	if err != nil {
		return JobWaitResult{}, err
	}
	initial := s.State
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	// Bound polling overhead for long waits without changing the 45 s deadline.
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
wait:
	for seconds > 0 && s.State == initial && (s.State == jobs.Queued || s.State == jobs.Running || s.State == jobs.Cancelling) {
		select {
		case <-ctx.Done():
			return JobWaitResult{}, ctx.Err()
		case <-timer.C:
			break wait
		case <-ticker.C:
			s, err = m.Get(id)
			if err != nil {
				return JobWaitResult{}, err
			}
		}
	}
	out := JobWaitResult{}
	out.Status, err = jobStatusView(s, false)
	if err != nil {
		return out, err
	}
	// Split the shared 2 KiB budget so stderr cannot hide stdout or vice versa.
	for _, stream := range []string{"stdout", "stderr"} {
		end, err := m.Read(id, stream, math.MaxInt64, 1)
		if err != nil {
			return out, err
		}
		cursor := end.TotalBytes - 1024
		if cursor < 0 {
			cursor = 0
		}
		tail, err := m.Read(id, stream, cursor, 1024)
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
