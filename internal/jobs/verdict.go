package jobs

import (
	"regexp"
	"strings"
)

// Token economy (08.12 audit): a finished test answers with a verdict and the
// failing lines only — not the whole job snapshot and not a log to page
// through. Compile errors are failures too: the audit saw project_test hide
// them behind a bare exit code.
var failureLine = regexp.MustCompile(`^(--- FAIL|FAIL\s|panic:|fatal error:|# |.*\.go:\d+:\d+: |.*: (undefined|cannot|no required module)|error:|ERROR|Traceback|E\s{2,}|AssertionError|npm ERR!)`)

const (
	maxFailureLines = 20
	maxFailureLen   = 200
)

// TestFailures returns at most 20 distinct failure lines, in order.
func TestFailures(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimRight(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || seen[trimmed] || !failureLine.MatchString(trimmed) {
			continue
		}
		if strings.HasPrefix(trimmed, "# ") && !strings.Contains(trimmed, "/") {
			continue // a markdown-ish heading, not a Go package header
		}
		seen[trimmed] = true
		if len(trimmed) > maxFailureLen {
			trimmed = trimmed[:maxFailureLen] + "…"
		}
		out = append(out, trimmed)
		if len(out) == maxFailureLines {
			break
		}
	}
	return out
}

// Verdict of a finished job: PASS, PASS_WITH_SKIPS, TIMEOUT or FAIL, with the
// failing lines read from the last 64 KiB of output. "" while it runs.
func (m *Manager) Verdict(s Snapshot) (string, []string) {
	if s.Active() {
		return "", nil
	}
	text := ""
	for _, stream := range []string{"stdout", "stderr"} {
		if tail, err := m.Read(s.ID, stream, -65536, 65536); err == nil {
			text += tail.Text + "\n"
		}
	}
	switch {
	case s.ExitCode != nil && *s.ExitCode == 0:
		if SkippedTests(text) > 0 {
			return "PASS_WITH_SKIPS", nil
		}
		return "PASS", nil
	case s.ResourceViolation != "" || strings.Contains(strings.ToLower(s.Error), "timeout"):
		return "TIMEOUT", TestFailures(text)
	}
	return "FAIL", TestFailures(text)
}

// Slim keeps what a caller acts on (incl. which queue ran it); PIDs and accounting stay in
// job_status for whoever needs them.
func (s Snapshot) Slim() Snapshot {
	return Snapshot{ID: s.ID, Command: s.Command, State: s.State, ExitCode: s.ExitCode, Error: s.Error, Queue: s.Queue,
		StartedAt: s.StartedAt, FinishedAt: s.FinishedAt, ResourceViolation: s.ResourceViolation,
		MemoryLimitBytes: s.MemoryLimitBytes, CPUQuotaPercent: s.CPUQuotaPercent, CPUTimeLimitSeconds: s.CPUTimeLimitSeconds}
}
