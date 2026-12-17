package capabilities

import (
	"strings"

	"mcpshka/internal/failure"
	"mcpshka/internal/readiness"
)

// workCategories are the tool families any development task needs. A blocker
// outside them is reported but does not send the agent into diagnostics: the
// 07.12 audit agent got capability_selftest admin as its first step (A-6).
var workCategories = map[string]bool{"fs": true, "exec": true, "job": true, "project": true, "git": true, "code": true, "tool": true}

// startWork is the first step when the work tools are not blocked.
var startWork = &failure.Action{Tool: "project_context", Arguments: map[string]any{}}

// SetBootstrapReadiness expects capabilities in name order so the first
// blocker stays stable across calls.
func (out *CapabilityBootstrap) SetBootstrapReadiness(caps []readiness.CapabilityReadiness) {
	out.Ready = out.BackendHealthy == "true"
	if out.Ready {
		return
	}
	out.Blocker = "no fresh backend readiness evidence; work tools are not blocked"
	out.NextSafeAction = startWork
	var first *readiness.CapabilityReadiness
	for i, c := range caps {
		if out.BackendHealthy == "false" && c.State != readiness.Blocked && c.State != readiness.Degraded ||
			out.BackendHealthy == "unknown" && c.State != readiness.Preflight {
			continue
		}
		category, _, _ := strings.Cut(c.Name, "_")
		if workCategories[category] {
			reason := c.Reason
			if reason == "" {
				reason = "backend readiness state is " + c.State
			}
			out.Blocker = c.Name + ": " + reason
			if out.BackendHealthy == "false" {
				out.NextSafeAction = &failure.Action{Tool: "capability_selftest", Arguments: map[string]any{"names": []string{c.Name}}}
			}
			return
		}
		if first == nil {
			first = &caps[i]
		}
	}
	if first != nil {
		reason := first.Reason
		if reason == "" {
			reason = "backend readiness state is " + first.State
		}
		out.Blocker = first.Name + ": " + reason + " (only this capability; work tools are not blocked — start with project_context)"
	}
}
