package agents

import "strings"

const defaultEffort = "medium"

type effortKey struct{}

// TaskAgentSpec carries a validated agent and its optional Codex setting.
type TaskAgentSpec struct {
	Name   string
	Effort string
}

// ParseTaskAgent accepts the broker's agent argument. Its zero result denotes an invalid selection.
func ParseTaskAgent(selection string) TaskAgentSpec {
	name, effort, explicit := strings.Cut(selection, ":")
	if !explicit && (name == Codex || name == Claude) {
		return TaskAgentSpec{Name: name}
	}
	if name == Codex && (effort == "low" || effort == defaultEffort || effort == "high") {
		return TaskAgentSpec{Name: name, Effort: effort}
	}
	return TaskAgentSpec{}
}
