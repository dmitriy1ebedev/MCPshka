package brokerdocker

import (
	"bytes"
	"encoding/json"
	"errors"

	"mcpshka/internal/lifecycleplan"
)

// LifecycleInspectTemplate is the only lifecycle projection admitted by the
// existing DockerRead policy. Neither the full State object nor config can leak.
const LifecycleInspectTemplate = "{{json .Id}}\n{{json .Name}}\n{{json .State.Status}}\n{{json .State.Running}}\n{{json .State.Paused}}\n{{json .State.Restarting}}\n{{json .State.Dead}}\n{{json .State.Pid}}\n{{json .RestartCount}}\n{{json .State.StartedAt}}\n{{json .State.FinishedAt}}"

// DecodeLifecycleInspection decodes the fixed projection, not raw Docker JSON.
// Callers must give the broker a registered name and pass the result through
// lifecycleplan.DockerInventory to verify identity and consistent state.
func DecodeLifecycleInspection(raw []byte) (lifecycleplan.DockerObservation, error) {
	const max = 4096
	bad := errors.New("invalid bounded Docker lifecycle projection")
	if len(raw) == 0 || len(raw) > max {
		return lifecycleplan.DockerObservation{}, bad
	}
	rows := bytes.Split(bytes.TrimSpace(raw), []byte{'\n'})
	var ob lifecycleplan.DockerObservation
	fields := []any{&ob.ID, &ob.Name, &ob.Status, &ob.Running, &ob.Paused,
		&ob.Restarting, &ob.Dead, &ob.PID, &ob.RestartCount, &ob.StartedAt, &ob.FinishedAt}
	if len(rows) != len(fields) {
		return lifecycleplan.DockerObservation{}, bad
	}
	for i, field := range fields {
		row := bytes.TrimSpace(rows[i])
		if bytes.Equal(row, []byte("null")) || json.Unmarshal(row, field) != nil {
			return lifecycleplan.DockerObservation{}, bad
		}
	}
	return ob, nil
}
