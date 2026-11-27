package codemode

import (
	"context"
	"time"

	"mcpshka/internal/jobs"
)

const responseBudget = 2 * time.Second

// RunWithJob returns quick scripts inline and hands off the same execution
// to job_wait/job_output when the interactive budget runs out.
func RunWithJob(ctx context.Context, in Input, host Host, manager *jobs.Manager) (Result, error) {
	if manager == nil && !in.Async {
		return Run(ctx, in, host)
	}
	inline := responseBudget
	if in.Async {
		inline = 0
	}
	seconds := clamp(in.TimeoutSeconds, 1, 600, defaultTimeoutSeconds) + int(slotWait/time.Second) + 2
	value, job, err := manager.RunCode(ctx, seconds, inline, func(c context.Context) (any, error) {
		return Run(c, in, host)
	})
	if err != nil {
		return Result{}, err
	}
	if job.ID != "" {
		return Result{Calls: []Call{}, Result: map[string]any{"job": job.ID, "next": "job_wait, then job_output"}}, nil
	}
	return value.(Result), nil
}
