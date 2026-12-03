package jobtools

import (
	"context"
	"testing"
	"time"

	"mcpshka/internal/jobs"
	"mcpshka/internal/policy"
	"mcpshka/internal/tools/processtools"
)

func TestCompactJobStatus(t *testing.T) {
	s := jobs.Snapshot{ID: "test", State: jobs.Running, BootID: "boot", StartTicks: 42, TimeoutSeconds: 1800, OutputLimitBytes: jobs.DefaultJobOutputLimit, MemoryLimitBytes: jobs.DefaultMemoryLimit, CPUTimeLimitSeconds: 1800, ProcessLimit: jobs.DefaultProcessLimit, CPUQuotaPercent: jobs.DefaultCPUQuotaPercent}
	out, err := processtools.JobStatusView(s, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"boot_id", "start_ticks", "finished_at", "started_at", "last_output_at", "reconciled_at", "timeout_seconds", "output_limit_bytes", "memory_limit_bytes", "cpu_time_limit_seconds", "process_limit", "cpu_quota_percent"} {
		if _, ok := out[key]; ok {
			t.Errorf("compact contains %s", key)
		}
	}
	s.TimeoutSeconds = 17
	out, err = processtools.JobStatusView(s, false)
	if err != nil || out["timeout_seconds"] != float64(17) {
		t.Fatalf("custom limit lost: %v %v", out, err)
	}
	out, err = processtools.JobStatusView(s, true)
	if err != nil || out["boot_id"] != "boot" {
		t.Fatalf("verbose lost details: %v %v", out, err)
	}
}

func TestJobWaitRunningAndDeadline(t *testing.T) {
	root := t.TempDir()
	m, err := jobs.New(t.TempDir(), &policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close(time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Wait(ctx, m, "", 1); err != context.Canceled {
		t.Fatalf("context cancellation: %v", err)
	}
	started, err := m.Start("sleep", []string{"0.2"}, root)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Wait(context.Background(), m, started.ID, 2)
	if err != nil || out.Status["state"] != "done" {
		t.Fatalf("did not wait for exit: %+v %v", out, err)
	}
	started, err = m.Start("sleep", []string{"5"}, root)
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	out, err = Wait(context.Background(), m, started.ID, 0)
	if err != nil || out.Status["state"] != "running" || time.Since(before) > time.Second {
		t.Fatalf("zero timeout blocked: %+v %v", out, err)
	}
	ctx, cancel = context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := Wait(ctx, m, started.ID, 2); err != context.DeadlineExceeded {
		t.Fatalf("context deadline: %v", err)
	}
}
