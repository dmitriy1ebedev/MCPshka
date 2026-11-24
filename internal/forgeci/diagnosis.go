package forgeci

import (
	"encoding/json"
	"strings"
)

// repeatedFailure is the shared terminal failure of the newest three runs
// (providers list runs newest first), or "" (S5.DIAGCI, 17–23.11: 34
// cancelled GitVerse runs in a row from repeated publish and cancel).
func repeatedFailure(statuses []string) string {
	if len(statuses) < 3 {
		return ""
	}
	s := statuses[0]
	switch s {
	case "failure", "failed", "cancelled", "canceled", "error", "timed_out":
	default:
		return ""
	}
	if statuses[1] != s || statuses[2] != s {
		return ""
	}
	return s
}

// RepeatedFailureStop refuses a republish whose commit already failed the
// same way three times; a new commit has no runs and publishes as before.
func RepeatedFailureStop(statusOut []byte) ([]byte, bool) {
	var report struct {
		Stop bool `json:"stop"`
	}
	if json.Unmarshal(statusOut, &report) != nil || !report.Stop {
		return nil, false
	}
	return statusOut, true
}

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
	statuses, runStatuses := []string{}, []string{}
	if runs, ok := report["runs"].([]any); ok {
		for _, r := range runs {
			if row, ok := r.(map[string]any); ok {
				s, _ := row["status"].(string)
				statuses = append(statuses, s)
				runStatuses = append(runStatuses, s)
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
	if recent, ok := report["recent_outcomes"].([]any); ok {
		runStatuses = runStatuses[:0]
		for _, s := range recent {
			if s, ok := s.(string); ok {
				runStatuses = append(runStatuses, s)
			}
		}
	}
	repeated := repeatedFailure(runStatuses)
	switch {
	case repeated != "":
		code, reason = "CI_REPEATED_FAILURE", "3 runs of this commit in a row ended "+repeated+": stop republishing and cancelling; file one card (issue_create) with the run ids and fix the cause"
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
	if repeated != "" {
		report["stop"] = true
	}
	out, err := json.Marshal(report)
	if err != nil {
		return raw
	}
	return out
}
