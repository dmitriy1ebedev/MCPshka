package toolcontract

import (
	"context"
	"crypto/sha256"
	"encoding/hex"

	"mcpshka/internal/failure"
)

// ApprovedTaskID is the stable broker identity of an approved preparation.
// Keep the historical namespace so an old receipt resolves to the same task.
func ApprovedTaskID(retryKey string) string {
	sum := sha256.Sum256([]byte("approved-task\x00" + retryKey))
	return hex.EncodeToString(sum[:16])
}

func observePendingApprovedPrepare(ctx context.Context, retryKey string, opts ProbeOptions, out map[string]any) {
	id := ApprovedTaskID(retryKey)
	out["handles"] = map[string]any{"id": id}
	out["next_safe_action"] = failure.Action{Tool: "admin", Arguments: map[string]any{"action": "status", "id": id}}
	out["live_state"] = "UNKNOWN"
	out["message"] = "The original task was not confirmed. Inspect this task ID only; do not prepare or execute it again."
	if opts.Observe == nil {
		return
	}
	ev, err := opts.Observe(ctx, map[string]any{"id": id})
	if err != nil || ev.State != "observed" || ev.Snapshot["id"] != id {
		return
	}
	state, _ := ev.Snapshot["state"].(string)
	switch state {
	case "AWAITING_FACE_ID", "RUNNING", "DONE", "FAILED":
		out["live_state"] = state
		out["outcome"] = "approved_task_observed"
		out["live"] = ev
		out["message"] = "The broker confirmed the original task. Read its current approval or result via admin status; never replay preparation."
	}
}
