// Package homeguard keeps the home ahead of heavy work (BUG-20261109-1:
// Zigbee2MQTT died under a go test run outside MCPshka limits). The root
// broker runs it: every minute it probes Zigbee2MQTT and MQTT and writes
// heavyqueue.HomeStatusFile, so the heavy queue holds new heavy work while the
// home is degraded; every five minutes it sets runtime CPU/IO weights — home
// containers and Docker high, user.slice (AI consoles) low with a 3-core cap.
// Runtime properties vanish on reboot; /etc/mcpshka/home-priority-off turns it
// all off.
package homeguard

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpshka/internal/heavyqueue"
)

const OffFile = "/etc/mcpshka/home-priority-off"

var (
	homeContainers = []string{"zigbee2mqtt", "mosquitto", "homeassistant", "matter-server"}
	probed         = []string{"zigbee2mqtt", "mosquitto"}
	adapterError   = regexp.MustCompile(`(?i)ASH_NCP_FATAL|ASH_ERROR|HOST_FATAL_ERROR|Adapter disconnected|adapter.*(timeout|timed out)`)
)

// Status is what the broker last observed; the heavy queue trusts it only
// while fresh.
type Status struct {
	State  string    `json:"state"` // ready | degraded
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
}

// Exec runs a host command; tests replace it.
type Exec func(ctx context.Context, name string, args ...string) ([]byte, error)

func hostExec(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "/usr/bin/docker" {
		if out, ok, err := engineAnswer(ctx, args); ok {
			return out, err
		}
	}
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// Run loops until ctx ends.
func Run(ctx context.Context, logf func(error)) {
	var lastWeights time.Time
	var mem MemSample
	for {
		if _, err := os.Stat(OffFile); err != nil {
			if time.Since(lastWeights) >= 5*time.Minute {
				if err := Weights(ctx, hostExec); err != nil {
					logf(err)
				}
				lastWeights = time.Now()
			}
			now := time.Now()
			st := Probe(ctx, hostExec, now)
			if cur, err := ReadMem(now); err == nil {
				// The home first; memory trouble holds heavy work just the same (MCP-159).
				if why := Thrash(mem, cur); why != "" && st.State == "ready" {
					st = Status{State: "degraded", Reason: why, At: st.At}
				}
				mem = cur
			}
			if err := Write(heavyqueue.HomeStatusFile, st); err != nil {
				logf(err)
			}
		} else {
			os.Remove(heavyqueue.HomeStatusFile)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Minute):
		}
	}
}

// Weights gives the home the CPU and disk first under contention.
func Weights(ctx context.Context, run Exec) error {
	high := []string{"CPUWeight=1000", "IOWeight=1000"}
	units := map[string][]string{
		"docker.service":     high,
		"containerd.service": high,
		"user.slice":         {"CPUWeight=30", "IOWeight=30", "CPUQuota=300%"},
	}
	for _, name := range homeContainers {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		id, err := run(c, "/usr/bin/docker", "inspect", "-f", idTemplate, name)
		cancel()
		if id := strings.TrimSpace(string(id)); err == nil && regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(id) {
			units["docker-"+id+".scope"] = high
		}
	}
	var first error
	for unit, props := range units {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		out, err := run(c, "/usr/bin/systemctl", append([]string{"set-property", "--runtime", "--", unit}, props...)...)
		cancel()
		if err != nil && first == nil {
			first = &weightError{unit, strings.TrimSpace(string(out)), err}
		}
	}
	return first
}

type weightError struct {
	unit, out string
	err       error
}

func (e *weightError) Error() string {
	return "home weights " + e.unit + ": " + e.err.Error() + " " + e.out
}

// Probe calls the home degraded only while a running Zigbee2MQTT or MQTT is
// unhealthy or the coordinator logged adapter errors in the last two minutes.
// A container stopped on purpose holds nothing.
func Probe(ctx context.Context, run Exec, now time.Time) Status {
	st := Status{State: "ready", At: now.UTC()}
	for _, name := range probed {
		c, cancel := context.WithTimeout(ctx, 10*time.Second)
		raw, err := run(c, "/usr/bin/docker", "inspect", "-f", statusTemplate, name)
		cancel()
		f := strings.Fields(string(raw))
		if err != nil || len(f) == 0 || f[0] != "running" {
			continue
		}
		if len(f) > 1 && f[1] == "unhealthy" {
			return Status{State: "degraded", Reason: name + " unhealthy", At: st.At}
		}
		if name != "zigbee2mqtt" {
			continue
		}
		c, cancel = context.WithTimeout(ctx, 15*time.Second)
		logs, err := run(c, "/usr/bin/docker", "logs", "--since", "2m", "--tail", "400", name)
		cancel()
		if m := adapterError.Find(logs); err == nil && m != nil {
			return Status{State: "degraded", Reason: "zigbee2mqtt: " + string(m) + " in the last 2 min", At: st.At}
		}
	}
	return st
}

// Write replaces the status file atomically (group mcpshka reads it).
func Write(path string, st Status) error {
	raw, _ := json.Marshal(st)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".home-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Chmod(0o640)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
