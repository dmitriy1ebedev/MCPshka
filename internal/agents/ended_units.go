package agents

import (
	"context"
	"os"
	"time"
)

// Both units must be observed inactive; a failed probe never proves death.
func TaskUnitsEnded(id string) bool {
	if !ValidTaskID(id) {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	runnerID := id
	for hops := 0; ; hops++ {
		t, err := ReadTask(runnerID)
		if hops == 0 && os.IsNotExist(err) {
			break
		}
		if err != nil || t.ID != runnerID {
			return false
		}
		if t.ResumeOf == "" || runnerID == ManualSuccessorID(t.ResumeOf) {
			break
		}
		if hops >= 4 || !ValidTaskID(t.ResumeOf) {
			return false
		}
		runnerID = t.ResumeOf
	}
	for _, unit := range []string{"mcpshka-agent-task-runner-" + runnerID + ".service", "mcpshka-agent-task-" + id + ".service"} {
		if ended, err := systemdUnits.ended(ctx, unit); err != nil || !ended {
			return false
		}
	}
	return true
}
