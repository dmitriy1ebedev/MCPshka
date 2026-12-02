package toolcontract

import (
	"context"

	"mcpshka/internal/effectreconcile"
	"mcpshka/internal/failure"
	"mcpshka/internal/idempotency"
)

func effectOperation(tool string) bool {
	switch tool {
	case "docker_action", "service_action", "ha_service_call", "git_provider_change", "project_commit":
		return true
	default:
		return false
	}
}

func probeEffect(ctx context.Context, store *idempotency.Store, in MutationProbeInput, owner string, backup effectreconcile.Observe) (effectreconcile.Verdict, bool) {
	if !effectOperation(in.Tool) {
		return effectreconcile.Verdict{}, false
	}
	key := in.Key
	if in.Tool == "git_provider_change" {
		key = "git-provider:" + owner + ":" + key
	}
	observe := effectreconcile.Resource
	if in.Tool == "ha_service_call" && backup != nil {
		observe = backup
	}
	return effectreconcile.Probe(ctx, store, key, in.Tool, owner, observe)
}

func jobOutcome(tool string, out map[string]any, e Evidence, handles, handlerOutput map[string]any, observeErr error) {
	if e.Probe != "job_status" && observeErr == nil {
		return
	}
	id := handles["job_id"]
	if id == nil {
		id = handles["id"]
	}
	if id == nil {
		return
	}
	switch e.Snapshot["state"] {
	case "done":
		out["outcome"] = "SUCCEEDED"
		if tool == "project_pipeline" && handlerOutput["state"] != "PASS" {
			// A successful worker exit does not export or attest a package.
			out["outcome"], out["worker_outcome"] = "FINALIZING", "SUCCEEDED"
			out["next_safe_action"] = failure.Action{Tool: "project_pipeline"}
			return
		}
	case "failed", "cancelled", "timed_out":
		out["outcome"] = "FAILED"
		if tool == "opencore_publish" && (e.Snapshot["state"] != "failed" || e.Snapshot["exit_code"] != float64(1)) {
			out["outcome"] = "UNKNOWN"
			out["next_safe_action"] = failure.Action{Tool: "job_output", Arguments: map[string]any{"job_id": id}}
			return
		}
	case "running", "QUEUED", "cancelling":
		out["outcome"] = "RUNNING"
	default:
		out["outcome"] = "UNKNOWN"
	}
	out["next_safe_action"] = failure.Action{Tool: "job_status", Arguments: map[string]any{"job_id": id}}
}

func jobOutcomeTool(tool string) bool {
	switch tool {
	case "opencore_publish", "project_test", "project_pipeline":
		return true
	default:
		return false
	}
}
