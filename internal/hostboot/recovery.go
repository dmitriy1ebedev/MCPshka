package hostboot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	LaneRecipe      = "lane-native-host-route-go-disable"
	dropIn          = "90-mcpshka-recovery.conf"
	laneRecoveryEnv = "LANE_GO_DISABLE=1"
)

type recipe struct {
	unit        string
	content     string
	environment string
}

var recipes = map[string]recipe{
	LaneRecipe: {
		unit:        "lane-native-host-route.service",
		content:     "[Service]\nEnvironment=" + laneRecoveryEnv + "\n",
		environment: laneRecoveryEnv,
	},
}

func RecipeForUnit(unit string) string {
	for name, r := range recipes {
		if r.unit == unit {
			return name
		}
	}
	return ""
}

func Validate(action, name string) error {
	if _, ok := recipes[name]; !ok {
		return errors.New("unknown systemd recovery recipe")
	}
	switch action {
	case "apply", "persist", "rollback", "status":
		return nil
	default:
		return errors.New("unknown systemd recovery action")
	}
}

type recovery struct {
	command    Command
	runtime    string
	persistent string
}

var System = recovery{Exec, "/run/systemd/system", "/etc/systemd/system"}

type RecoveryStatus struct {
	Unit       string `json:"unit"`
	State      string `json:"state"`
	Runtime    bool   `json:"runtime_drop_in"`
	Persistent bool   `json:"persistent_drop_in"`
	Loaded     bool   `json:"drop_in_loaded"`
	Active     string `json:"active_state"`
	Sub        string `json:"sub_state"`
	Result     string `json:"result"`
	Job        string `json:"job,omitempty"`
	Restarts   string `json:"restarts,omitempty"`
	Error      string `json:"error,omitempty"`
}

func (r recovery) systemctl(ctx context.Context, args ...string) ([]byte, error) {
	return r.command(ctx, "/usr/bin/systemctl", args...)
}

func (r recovery) Status(ctx context.Context, name string) (RecoveryStatus, error) {
	if err := Validate("status", name); err != nil {
		return RecoveryStatus{}, err
	}
	p := recipes[name]
	v, _, err := r.observe(ctx, p)
	return v, err
}

func (r recovery) observe(ctx context.Context, p recipe) (RecoveryStatus, map[string]string, error) {
	v := RecoveryStatus{Unit: p.unit}
	var err error
	v.Runtime, err = filePresent(r.runtime, p)
	if err != nil {
		return v, nil, err
	}
	v.Persistent, err = filePresent(r.persistent, p)
	if err != nil {
		return v, nil, err
	}
	raw, err := r.systemctl(ctx, "show", "--all", "--property=LoadState,Type,ActiveState,SubState,Result,Job,NRestarts,DropInPaths,Environment,ExecMainCode,ExecMainStatus,ExecMainExitTimestampMonotonic", "--", p.unit)
	if err != nil {
		return v, nil, err
	}
	props := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if k, value, ok := strings.Cut(line, "="); ok {
			props[k] = value
		}
	}
	if props["LoadState"] != "loaded" || props["Type"] != "oneshot" {
		return v, nil, errors.New("recovery requires the allowlisted loaded oneshot unit")
	}
	dropIns := strings.Fields(props["DropInPaths"])
	runtimeLoaded := slices.Contains(dropIns, filepath.Join(r.runtime, p.unit+".d", dropIn))
	persistentLoaded := slices.Contains(dropIns, filepath.Join(r.persistent, p.unit+".d", dropIn))
	matchesEnv := slices.Contains(strings.Fields(props["Environment"]), p.environment)
	v.Loaded = (v.Persistent && persistentLoaded || !v.Persistent && v.Runtime && runtimeLoaded) && matchesEnv
	v.Active, v.Sub, v.Result, v.Job, v.Restarts = props["ActiveState"], props["SubState"], props["Result"], props["Job"], props["NRestarts"]
	if v.Job == "0" {
		v.Job = ""
	}
	v.State = "absent"
	if !v.Runtime && !v.Persistent && (runtimeLoaded || persistentLoaded) {
		v.State = "reload_pending"
	}
	if v.Runtime || v.Persistent {
		switch {
		case !v.Loaded:
			v.State = "reload_pending"
		case successful(v, props):
			v.State = "verified"
		case v.Job != "" || v.Active == "activating":
			v.State = "start_pending"
		default:
			v.State = "unverified"
		}
	}
	return v, props, nil
}

func successful(v RecoveryStatus, p map[string]string) bool {
	return v.Job == "" && v.Result == "success" && p["ExecMainCode"] == "1" && p["ExecMainStatus"] == "0" &&
		(v.Active == "active" && v.Sub == "exited" || v.Active == "inactive" && v.Sub == "dead")
}

func (r recovery) change(ctx context.Context, action, name string) (RecoveryStatus, error) {
	if err := Validate(action, name); err != nil {
		return RecoveryStatus{}, err
	}
	p := recipes[name]
	v, before, err := r.observe(ctx, p)
	if err != nil && action != "rollback" {
		return v, err
	}
	switch action {
	case "apply":
		if v.State == "verified" {
			return v, nil
		}
		if !v.Runtime && !v.Persistent && successful(v, before) {
			v.State = "already_healthy"
			return v, nil
		}
		if !v.Persistent {
			err = changeFile(r.runtime, p, true)
		}
		if err == nil {
			_, err = r.systemctl(ctx, "daemon-reload")
		}
		if err == nil {
			_, err = r.systemctl(ctx, "reset-failed", "--", p.unit)
		}
		if err == nil {
			_, err = r.systemctl(ctx, "start", "--no-block", "--", p.unit)
		}
		if err == nil {
			return r.verifyStart(ctx, p, before["ExecMainExitTimestampMonotonic"])
		}
	case "persist":
		if v.State != "verified" {
			return v, errors.New("verify a successful start with the runtime drop-in before persisting")
		}
		if err = changeFile(r.persistent, p, true); err == nil {
			_, err = r.systemctl(ctx, "daemon-reload")
		}
		if err == nil {
			v, _, err = r.observe(ctx, p)
			if err == nil && v.State != "verified" {
				return v, errors.New("persistent drop-in has not been verified")
			}
		}
		if err == nil {
			err = changeFile(r.runtime, p, false)
		}
	case "rollback":
		// Check both files up front. A conflicting drop-in is the owner's.
		for _, path := range []string{r.runtime, r.persistent} {
			if _, err := filePresent(path, p); err != nil {
				return v, err
			}
		}
		if err = changeFile(r.runtime, p, false); err == nil {
			err = changeFile(r.persistent, p, false)
		}
		if err == nil {
			_, err = r.systemctl(ctx, "daemon-reload")
		}
	case "status":
		return v, nil
	}
	if err != nil {
		return v, err
	}
	v, _, err = r.observe(ctx, p)
	if err == nil && action == "rollback" && v.State != "absent" {
		return v, errors.New("manager still reports the recovery drop-in")
	}
	return v, err
}

func (r recovery) verifyStart(ctx context.Context, p recipe, previousExit string) (RecoveryStatus, error) {
	probe, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var last RecoveryStatus
	for {
		v, props, err := r.observe(probe, p)
		if err == nil {
			last = v
			if v.State == "verified" && props["ExecMainExitTimestampMonotonic"] != previousExit {
				return v, nil
			}
			if last.State == "verified" {
				last.State = "start_pending"
			}
		}
		select {
		case <-probe.Done():
			if last.Unit == "" {
				return v, probe.Err()
			}
			return last, nil
		case <-tick.C:
		}
	}
}

// Worker accepts only pinned recovery recipes. It is called by the root broker
// in a bounded transient unit, which also serializes concurrent mutations.
func Worker(ctx context.Context, args []string) ([]byte, error) {
	if os.Geteuid() != 0 || len(args) != 2 || args[0] == "status" {
		return nil, errors.New("invalid systemd recovery worker request")
	}
	if err := Validate(args[0], args[1]); err != nil {
		return nil, err
	}
	v, err := System.change(ctx, args[0], args[1])
	if err != nil {
		v.State, v.Error = "needs_reconciliation", fmt.Sprintf("%s: %v", args[0], err)
	}
	return json.Marshal(v)
}
