package projectctx

import (
	"context"
	"time"

	"mcpshka/internal/audit"
	"mcpshka/internal/authn"
	"mcpshka/internal/failure"
	"mcpshka/internal/filesystem"
	"mcpshka/internal/gitops"
	"mcpshka/internal/jobs"
)

type Step struct {
	Tool     string    `json:"tool"`
	Result   string    `json:"result"`
	Time     time.Time `json:"time"`
	Commit   string    `json:"commit,omitempty"`
	JobID    string    `json:"job_id,omitempty"`
	ExitCode *int      `json:"exit_code,omitempty"`
}

// StepScope binds mutation evidence to one authenticated principal and worktree.
func StepScope(ctx context.Context, m *jobs.Manager, tool string, input map[string]any) (root, owner string) {
	switch tool {
	case "fs_patch", "fs_write", "fs_move", "fs_mkdir", "project_test", "project_commit":
	default:
		return "", ""
	}
	if principal := authn.Principal(ctx); m != nil && principal != "" {
		path, _ := input["path"].(string)
		if tool == "fs_move" {
			path, _ = input["source"].(string)
		}
		if path != "" {
			git := gitops.New(m.Policy())
			root, err := git.RepoRoot(path)
			if err != nil {
				anchor, _ := filesystem.ExistingAnchor(path)
				root, _ = git.RepoRoot(anchor)
			}
			return root, authn.HashToken(principal)
		}
	}
	return "", ""
}

func RecordStep(details map[string]any, root, owner string, output map[string]any, toolFailed bool) {
	if root == "" {
		return
	}
	details["worktree"], details["principal_sha256"] = root, owner
	if toolFailed {
		details["step_result"] = "failed"
	}
	if commit, _ := output["commit"].(string); commit != "" {
		details["commit"] = commit
	}
	if job, ok := output["job"].(map[string]any); ok {
		details["job_id"] = job["id"]
	}
}

func (out *Context) readLastStep(ctx context.Context, m *jobs.Manager) {
	principal := authn.Principal(ctx)
	log := m.AuditLogger()
	if principal == "" || log == nil {
		return
	}
	owner := authn.HashToken(principal)
	_, _ = log.Recent(ctx, time.Time{}, func(e audit.Event) {
		if e.Type != "mutation_contract" || e.Details["worktree"] != out.Root || e.Details["principal_sha256"] != owner ||
			(out.LastStep != nil && !e.Time.After(out.LastStep.Time)) {
			return
		}
		step := &Step{Time: e.Time, Result: e.Result}
		if result, _ := e.Details["step_result"].(string); result != "" {
			step.Result = result
		}
		step.Tool, _ = e.Details["tool"].(string)
		step.Commit, _ = e.Details["commit"].(string)
		step.JobID, _ = e.Details["job_id"].(string)
		out.LastStep = step
	})
	step := out.LastStep
	if step == nil {
		return
	}
	out.Next = &failure.Action{Tool: "git_status", Arguments: map[string]any{"path": out.Root}}
	if step.Result != "completed" {
		return
	}
	if step.JobID == "" {
		if step.Tool != "project_commit" {
			out.Next.Tool = "project_test"
		}
		return
	}
	if job, err := m.Get(step.JobID); err == nil {
		step.Result, step.ExitCode = string(job.State), job.ExitCode
		switch {
		case job.Active():
			out.Next = &failure.Action{Tool: "job_status", Arguments: map[string]any{"job_id": step.JobID}}
			return
		case job.State == jobs.Done && job.ExitCode != nil && *job.ExitCode == 0:
			if out.Git.Dirty {
				out.Next.Tool = "project_commit"
			}
			return
		}
	}
	out.Next = &failure.Action{Tool: "job_output", Arguments: map[string]any{"job_id": step.JobID}}
}
