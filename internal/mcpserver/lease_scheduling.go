package mcpserver

import (
	"mcpshka/internal/jobs"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/workflow"
)

func leaseSchedulingStatus(s projectlease.Status, a jobs.ProjectActivity, claim *workflow.Run, err error) ProjectLeaseRecoveryStatus {
	out := leaseRecoveryStatus(s, a)
	if err != nil {
		out.WriterScopeState = "unknown"
		out.NextAction = "reconcile_durable_authority_before_writing"
		out.RecoveryBlockers = append(out.RecoveryBlockers, "workflow_authority_unverified")
		return out
	}
	if claim != nil {
		out.WriterScopeState = "busy"
		out.NextAction = "reconcile_existing_workflow_or_use_independent_scope"
		out.RecoveryBlockers = append(out.RecoveryBlockers, "workflow_claim_pending")
	}
	return out
}
