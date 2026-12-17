package lifecycleplan

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"
)

// DockerObservation is projected from a single trusted Docker inspect snapshot.
// The provider must not build it from client data or from separate name lookups.
type DockerObservation struct {
	ID, Name, Status, StartedAt, FinishedAt string
	Running, Paused, Restarting, Dead       bool
	PID, RestartCount                       int
}

// DockerInventory binds a server-owned name registry to a read-only observer.
// An entry's boolean marks management-path membership, not permission to mutate.
// This adapter never advertises mutation capabilities.
type DockerInventory struct {
	registered map[string]bool
	inspect    func(context.Context, string) (DockerObservation, error)
}

// NewDockerInventory snapshots the trusted registry. Request handlers must not
// assemble this registry or inject an inspect callback from request data.
func NewDockerInventory(registered map[string]bool, inspect func(context.Context, string) (DockerObservation, error)) DockerInventory {
	copyOfRegistry := make(map[string]bool, len(registered))
	for name, control := range registered {
		copyOfRegistry[name] = control
	}
	return DockerInventory{registered: copyOfRegistry, inspect: inspect}
}

func (inv DockerInventory) Observe(ctx context.Context, target Target) (Record, error) {
	control, ok := inv.registered[target.Name]
	if !ok || target.Kind != "docker" || !validName.MatchString(target.Name) || inv.inspect == nil {
		return Record{}, errors.New("Docker lifecycle target not registered")
	}
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	ob, err := inv.inspect(ctx, target.Name)
	if err != nil {
		// A backend error may contain private daemon diagnostics.
		return Record{}, errors.New("Docker lifecycle observation unavailable")
	}
	if err := ctx.Err(); err != nil {
		return Record{}, err
	}
	bad := errors.New("Docker lifecycle observation unverified")
	if ob.Name != "/"+target.Name || !validIdentity.MatchString(ob.ID) ||
		ob.Paused || ob.Restarting || ob.Dead || ob.RestartCount < 0 {
		return Record{}, bad
	}
	started, errStart := time.Parse(time.RFC3339Nano, ob.StartedAt)
	finished, errFinish := time.Parse(time.RFC3339Nano, ob.FinishedAt)
	if errStart != nil || errFinish != nil || started.IsZero() {
		return Record{}, bad
	}
	var state string
	switch {
	case ob.Status == "running" && ob.Running && ob.PID > 0 &&
		(finished.IsZero() || finished.Before(started)):
		state = "running"
	case ob.Status == "exited" && !ob.Running && ob.PID == 0 &&
		!finished.IsZero() && !finished.Before(started):
		state = "stopped"
	default:
		return Record{}, bad
	}
	generation := sha256.Sum256([]byte(strings.Join([]string{
		"mcpshka.docker-generation/v1", ob.ID, state,
		started.UTC().Format(time.RFC3339Nano), finished.UTC().Format(time.RFC3339Nano),
		strconv.Itoa(ob.PID), strconv.Itoa(ob.RestartCount),
	}, "\x00")))
	return Record{
		Identity: ob.ID, Generation: hex.EncodeToString(generation[:]),
		State: state, Actions: []string{"status"}, ControlPath: control,
	}, nil
}
