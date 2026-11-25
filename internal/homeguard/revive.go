package homeguard

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// reviveTemplate is what Revive needs to tell a crash from a stop.
const reviveTemplate = "{{.State.Status}} {{.State.ExitCode}} {{.State.FinishedAt}}"

// Reviver starts a crashed home container again. 25.11 04:46 Zigbee2MQTT
// exited on «Adapter disconnected» under a heavy job and stayed down until a
// manual docker start: Docker's restart policy had given up. A stop by
// docker stop/compose (exit 0, 137, 143) is the owner's and is left alone;
// at most three starts per container an hour, then the home stays degraded
// for a person to look at.
type Reviver struct {
	starts map[string][]time.Time
}

const reviveBudget = 3

// Revive returns one line per container it started (or failed to start).
func (r *Reviver) Revive(ctx context.Context, run Exec, now time.Time) []string {
	if r.starts == nil {
		r.starts = map[string][]time.Time{}
	}
	var out []string
	for _, name := range probed {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		raw, err := run(c, "/usr/bin/docker", "inspect", "-f", reviveTemplate, name)
		cancel()
		f := strings.Fields(string(raw))
		if err != nil || len(f) < 3 || f[0] != "exited" {
			continue
		}
		code, err := strconv.Atoi(f[1])
		if err != nil || code == 0 || code == 137 || code == 143 {
			continue
		}
		if at, err := time.Parse(time.RFC3339Nano, f[2]); err != nil || now.Sub(at) > 24*time.Hour {
			continue // an old exit nobody restarted is not ours to undo
		}
		recent := r.starts[name][:0]
		for _, t := range r.starts[name] {
			if now.Sub(t) < time.Hour {
				recent = append(recent, t)
			}
		}
		r.starts[name] = recent
		if len(recent) >= reviveBudget {
			continue
		}
		r.starts[name] = append(recent, now)
		c, cancel = context.WithTimeout(ctx, 60*time.Second)
		_, err = run(c, "/usr/bin/docker", "start", name)
		cancel()
		if err != nil {
			out = append(out, fmt.Sprintf("homeguard: %s crashed (exit %d), docker start failed: %v", name, code, err))
			continue
		}
		out = append(out, fmt.Sprintf("homeguard: %s crashed (exit %d), started again (%d/%d this hour)", name, code, len(r.starts[name]), reviveBudget))
	}
	return out
}
