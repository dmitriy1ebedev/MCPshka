package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"mcpshka/internal/jobs"
)

// runExecCompat bridges legacy command aliases to services wired by the server.
func (d *serverDeps) runExecCompat(ctx context.Context, in ExecStartInput) (jobs.Snapshot, bool, error) {
	manager := d.manager
	// Compatibility routes of `exec_start command=mcpshka <sub> …` for
	// clients with old schemas: one table instead of 17 identical ifs;
	// workdir marks the routes that check the workdir first.
	if self := in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka"; self && len(in.Args) > 0 {
		type compatRoute struct {
			workdir bool
			run     func() (jobs.Snapshot, error)
		}
		routes := map[string]compatRoute{
			"candidate-image":     {false, func() (jobs.Snapshot, error) { return candidatePublishCompat(ctx, manager, d.leases, in) }},
			"executor-fence":      {false, func() (jobs.Snapshot, error) { return executorFenceCompat(ctx, manager, in) }},
			"executor-canary":     {false, func() (jobs.Snapshot, error) { return executorCanaryCompat(ctx, manager, in) }},
			"health-snapshot":     {false, func() (jobs.Snapshot, error) { return healthSnapshotCompat(ctx, manager, d.healthCollector, in) }},
			"release-prepare":     {false, func() (jobs.Snapshot, error) { return releasePrepareCompat(ctx, manager, d.idempotencyStore, in) }},
			"admin-archive":       {false, func() (jobs.Snapshot, error) { return adminArchiveCompat(ctx, manager, in) }},
			"codex-session":       {false, func() (jobs.Snapshot, error) { return codexSessionCompat(ctx, manager, in) }},
			"artifact-upload":     {false, func() (jobs.Snapshot, error) { return artifactUploadCompat(ctx, manager, d.inbox, in) }},
			"lease-review":        {false, func() (jobs.Snapshot, error) { return leaseReviewCompat(manager, d.leases, in) }},
			"recovery-diagnose":   {false, func() (jobs.Snapshot, error) { return recoveryDiagnosisCompat(ctx, manager, d.leases, in) }},
			"work-yield":          {false, func() (jobs.Snapshot, error) { return workYieldCompat(ctx, manager, d.leases, in) }},
			"lease-heartbeat":     {false, func() (jobs.Snapshot, error) { return leaseHeartbeatCompat(manager, d.leases, in) }},
			"project-context":     {true, func() (jobs.Snapshot, error) { return projectContextCompat(ctx, manager, in) }},
			"integration-worker":  {false, func() (jobs.Snapshot, error) { return integrationWorkerCompat(ctx, manager, in) }},
			"integration-recover": {false, func() (jobs.Snapshot, error) { return integrationRecoveryCompat(ctx, manager, in) }},
			"integration":         {true, func() (jobs.Snapshot, error) { return integrationCompat(ctx, d.integrations, manager, in) }},
			"pipeline":            {true, func() (jobs.Snapshot, error) { return pipelineCompat(d.pipelines, manager, in) }},
		}
		if route, ok := routes[in.Args[0]]; ok {
			if route.workdir {
				if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
					return jobs.Snapshot{}, true, err
				}
			}
			out, err := route.run()
			return out, true, err
		}
	}
	if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && (in.Args[0] == "project-task" || in.Args[0] == "lease-reconcile") {
		if len(in.Env) > 0 || in.ApprovalToken != "" || in.PlanHash != "" || strings.TrimSpace(in.IdempotencyKey) == "" {
			return jobs.Snapshot{}, true, errors.New("managed recovery requires retry key and no overrides")
		}
		if _, err := manager.Policy().CheckWorkdir(in.Workdir); err != nil {
			return jobs.Snapshot{}, true, err
		}
		var data any
		if in.Args[0] == "project-task" {
			if len(in.Args) != 3 {
				return jobs.Snapshot{}, true, errors.New("project-task requires project path and workflow")
			}
			out, err := runIdempotent(d.idempotencyStore, in.IdempotencyKey, "project-task", in.Args, func() (ProjectRunResult, error) {
				return startManagedWorkflow(manager, d.leases, d.deploys, d.profiles, ProjectRunInput{Path: in.Args[1], Workflow: in.Args[2], Managed: true, IdempotencyKey: in.IdempotencyKey})
			})
			if err != nil {
				return jobs.Snapshot{}, true, err
			}
			return out.Job, true, nil
		}
		if len(in.Args) != 2 {
			return jobs.Snapshot{}, true, errors.New("lease-reconcile requires project path")
		}
		out, err := d.leases.RecoverManaged(in.Args[1], manager, d.deploys)
		if err != nil {
			return jobs.Snapshot{}, true, err
		}
		data = out
		raw, err := json.Marshal(data)
		if err != nil {
			return jobs.Snapshot{}, true, err
		}
		receipt, err := manager.StoreReceipt(in.Command, in.Args, in.Workdir, string(raw))
		return receipt, true, err
	}
	if (in.Command == "mcpshka" || in.Command == "/usr/local/bin/mcpshka") && len(in.Args) > 0 && (in.Args[0] == "knowledge" || in.Args[0] == "diag") {
		out, err := runIdempotent(d.idempotencyStore, in.IdempotencyKey, "knowledge-diag-compat", in.Args, func() (jobs.Snapshot, error) { return knowledgeDIAGCompat(ctx, manager, in) })
		return out, true, err
	}
	return jobs.Snapshot{}, false, nil
}
