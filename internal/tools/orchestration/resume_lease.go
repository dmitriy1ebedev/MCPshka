package orchestration

import (
	"context"
	"errors"
	"time"

	"mcpshka/internal/agents"
)

var resumeUnitsEnded = agents.TaskUnitsEnded

func recoverResumeLease(ctx context.Context, t *agents.Task, session, owner string, d AgentDeps) error {
	if t.ResumedBy != "" {
		return errors.New("task already resumed; observe agent_task_status id=" + t.ResumedBy)
	}
	if t.State == "done" {
		return errors.New("task is already finished; observe agent_task_status")
	}
	if !resumeUnitsEnded(t.ID) {
		return errors.New("task runner or attempt active or unobservable: HOLD; observe original agent_task_status")
	}
	if t.State == "running" || t.State == "QUEUED" {
		t.State = "unknown"
	}
	if d.LeaseHeldBy != nil && d.LeaseHeldBy(t.Path, "agent-task:"+t.ID) {
		var outcome string
		if d.ReleaseTaskLease != nil {
			outcome = d.ReleaseTaskLease(ctx, session, owner, *t)
		}
		if d.LeaseHeldBy(t.Path, "agent-task:"+t.ID) {
			return errors.New("task lease remains held: HOLD; reconcile original agent_task lease: " + outcome)
		}
	}
	// A dead runner cannot honor its old quota timer; explicit resume owns it.
	if t.State == "quota" || t.State == "retry_scheduled" {
		t.ResumeAt = time.Time{}
	}
	return agents.CheckResume(ctx, *t, d.LeaseHeldBy)
}
