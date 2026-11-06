package mission

import (
	"context"
	"testing"
)

func TestMissionMaintenanceContinuesProvenTaskWithoutChatTurn(t *testing.T) {
	f := controllerFixture(t)
	s := f.start(t)
	f.accepted["P1"], f.accepted["P2"] = true, true
	cold := NewController(f.service.db, f.service.git, f.service.call)
	if err := cold.Maintain(); err != nil {
		t.Fatal(err)
	}
	stored, _, err := cold.load(s.ID)
	if err != nil || stored.State != "DONE" || stored.Current != 2 {
		t.Fatal("maintenance failed to checkpoint acceptance", stored, err)
	}
	before := len(stored.History)
	if err := cold.Maintain(); err != nil {
		t.Fatal(err)
	}
	stored, _, _ = cold.load(s.ID)
	if len(stored.History) != before {
		t.Fatal("terminal maintenance churned history")
	}
	for _, name := range f.calls {
		if name == "agent_task" || name == "roadmap_run" {
			t.Fatal("maintenance launched AI")
		}
	}
}
func TestMissionMaintenancePreservesPause(t *testing.T) {
	f := controllerFixture(t)
	s := f.start(t)
	if _, err := f.service.Pause(ControlInput{ID: s.ID}); err != nil {
		t.Fatal(err)
	}
	f.accepted["P1"], f.accepted["P2"] = true, true
	if err := f.service.Maintain(); err != nil {
		t.Fatal(err)
	}
	s, err := f.service.Status(context.Background(), s.ID)
	if err != nil || s.State != "PAUSED" || len(s.Checkpoints) != 0 {
		t.Fatal(s, err)
	}
}
