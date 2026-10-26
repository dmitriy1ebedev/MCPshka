package jobs

import (
	"errors"

	"mcpshka/internal/policy"
)

// RecoveryResourcesGone is a non-signalling fresh resource proof for the root
// lease controller. Native terminal receipts predate resources_released; their
// exact process/group identity must be checked instead of waiting forever.
func RecoveryResourcesGone(s Snapshot) (bool, error) {
	if !isTerminal(s.State) {
		return false, nil
	}
	if s.External != nil {
		return s.ResourcesReleased, nil
	}
	if s.ResourcesReleased {
		return true, nil
	}
	if s.PID == 0 && s.CommandClass == policy.ClassReadOnly && s.StartedAt.Equal(s.FinishedAt) && !s.FinishedAt.IsZero() {
		return true, nil
	}
	if s.PID <= 0 || s.StartTicks == 0 || s.BootID == "" {
		return false, errors.New("native job lacks process/group binding: HOLD")
	}
	return unknownGroupGone(&Job{PID: s.PID, StartTicks: s.StartTicks, BootID: s.BootID, ScopeUnit: s.ScopeUnit})
}
