package forgeci

import (
	"encoding/json"
	"strings"
)

// StatusDiagnosis distinguishes observations from guesses about billing.
func StatusDiagnosis(provider string, raw []byte) []byte {
	if provider != "gitverse" && provider != "moshub" {
		return raw
	}
	var report map[string]any
	if json.Unmarshal(raw, &report) != nil {
		return raw
	}
	code := "CI_CAUSE_UNKNOWN"
	reason := "No verified quota or runner-capacity evidence"
	statuses := []string{}
	if runs, ok := report["runs"].([]any); ok {
		for _, r := range runs {
			if row, ok := r.(map[string]any); ok {
				s, _ := row["status"].(string)
				statuses = append(statuses, s)
			}
		}
	}
	if jobs, ok := report["jobs"].(map[string]any); ok {
		for _, s := range jobs {
			if s, ok := s.(string); ok {
				statuses = append(statuses, s)
			}
		}
	}
	waiting, cancelled, unavailable := false, len(statuses) > 0, len(statuses) > 0
	for _, s := range statuses {
		pending := s == "waiting" || s == "queued" || s == "pending" || s == "created" || s == "waiting_for_resource"
		stopped := s == "cancelled" || s == "canceled"
		waiting = waiting || pending
		cancelled = cancelled && stopped
		unavailable = unavailable && (pending || stopped)
	}
	switch {
	case waiting && unavailable:
		code, reason = "CI_NO_RUNNER", "Runs wait for execution capacity; shard may move to a live provider"
	case cancelled:
		code, reason = "CI_PLATFORM_CANCELLED", "Provider cancelled execution; quota is not verified"
	case report["state"] == "passed" || report["state"] == "observed_pass":
		code, reason = "CI_OK", "Provider returned successful source-bound evidence"
	case strings.Contains(strings.ToLower(string(raw)), "quota_exhausted"):
		code, reason = "CI_QUOTA_EXHAUSTED", "Provider explicitly reported exhausted quota"
	}
	report["diagnosis"] = map[string]any{"code": code, "reason": reason, "quota_remaining": nil}
	out, err := json.Marshal(report)
	if err != nil {
		return raw
	}
	return out
}
