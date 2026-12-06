package agents

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTaskUnitsEndedRequiresBothObserved(t *testing.T) {
	old := systemdUnits
	defer func() { systemdUnits = old }()
	for _, state := range []string{"gone", "runner_live", "attempt_live", "probe_failed"} {
		var seen []string
		systemdUnits.ended = func(_ context.Context, unit string) (bool, error) {
			seen = append(seen, unit)
			if state == "probe_failed" {
				return false, errors.New("bus unavailable")
			}
			return !(state == "runner_live" && strings.Contains(unit, "runner")) && !(state == "attempt_live" && !strings.Contains(unit, "runner")), nil
		}
		if got := TaskUnitsEnded("0123456789abcdef"); got != (state == "gone") {
			t.Fatal(state, got)
		}
		if state == "gone" && len(seen) != 2 {
			t.Fatal(seen)
		}
	}
	if TaskUnitsEnded("../bad") {
		t.Fatal("invalid id")
	}
}

func TestTaskUnitsEndedFollowsAutomaticSuccessorRunner(t *testing.T) {
	oldDir, oldUnits := taskDir, systemdUnits
	t.Cleanup(func() { taskDir, systemdUnits = oldDir, oldUnits })
	taskDir = t.TempDir()
	parent := "0123456789abcdef"
	auto := "0011223344556677"
	manual := ManualSuccessorID(parent)
	for _, row := range []Task{{ID: parent}, {ID: auto, ResumeOf: parent}, {ID: manual, ResumeOf: parent}, {ID: "1234567890abcdef", ResumeOf: "fedcba9876543210"}} {
		if err := saveTask(row); err != nil {
			t.Fatal(err)
		}
	}
	seen := ""
	systemdUnits.ended = func(_ context.Context, unit string) (bool, error) {
		seen = unit
		return !strings.Contains(unit, "-runner-"+parent+"."), nil
	}
	if TaskUnitsEnded(auto) || seen != "mcpshka-agent-task-runner-"+parent+".service" {
		t.Fatal("live original runner was skipped", seen)
	}
	if !TaskUnitsEnded(manual) {
		t.Fatal("manual successor shares its predecessor's runner")
	}
	if TaskUnitsEnded("1234567890abcdef") {
		t.Fatal("missing ancestor was accepted")
	}
}
