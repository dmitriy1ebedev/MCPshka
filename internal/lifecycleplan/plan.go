// Package lifecycleplan builds inert, digest-bound maintenance previews.
// It executes nothing and grants no operational authority.
package lifecycleplan

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

const MinRecoverySeconds, MaxRecoverySeconds = 30, 300

type Target struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type Request struct {
	Target          Target `json:"target"`
	Action          string `json:"action"`
	RecoverySeconds int    `json:"recovery_seconds,omitempty"`
}

// Record is a trusted backend observation and policy, never client input.
// Identity pins the actual container or unit; Generation pins its current observed state.
type Record struct {
	Identity    string
	Generation  string
	State       string
	Actions     []string
	ControlPath bool
}

type Inventory map[Target]Record

type Plan struct {
	Request         Request  `json:"request"`
	Identity        string   `json:"identity"`
	Generation      string   `json:"generation"`
	InitialState    string   `json:"initial_state"`
	ConfirmRequired bool     `json:"confirm_required"`
	RecoveryAction  string   `json:"recovery_action,omitempty"`
	Steps           []string `json:"steps"`
	Digest          string   `json:"digest"`
}

var validName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
var validIdentity = regexp.MustCompile(`^[0-9a-f]{64}$`)

func Build(r Request, inventory Inventory) (Plan, error) {
	if !validName.MatchString(r.Target.Name) || (r.Target.Kind != "docker" &&
		(r.Target.Kind != "systemd" || !strings.HasSuffix(r.Target.Name, ".service"))) {
		return Plan{}, errors.New("invalid lifecycle target")
	}
	switch r.Action {
	case "status", "start", "restart":
		if r.RecoverySeconds != 0 {
			return Plan{}, errors.New("recovery timeout is supported only for stop")
		}
	case "stop":
		if r.RecoverySeconds < MinRecoverySeconds || r.RecoverySeconds > MaxRecoverySeconds {
			return Plan{}, errors.New("stop requires a recovery window of 30–300 seconds")
		}
	default:
		return Plan{}, errors.New("unsupported lifecycle action")
	}
	s, ok := inventory[r.Target]
	if !ok || !slices.Contains(s.Actions, r.Action) {
		return Plan{}, errors.New("lifecycle target/action is not registered")
	}
	if !validIdentity.MatchString(s.Identity) || s.Generation == "" || len(s.Generation) > 160 ||
		(s.State != "running" && s.State != "stopped") {
		return Plan{}, errors.New("lifecycle identity or state is unverified")
	}
	if r.Action != "status" && (s.ControlPath || strings.HasPrefix(strings.ToLower(r.Target.Name), "mcpshka")) {
		return Plan{}, errors.New("control-path mutation requires the dedicated recovery route")
	}
	p := Plan{Request: r, Identity: s.Identity, Generation: s.Generation, InitialState: s.State}
	switch r.Action {
	case "status":
		p.Steps = []string{"status"}
	case "start":
		if s.State == "running" {
			p.Steps = []string{"status"}
			break
		}
		p.ConfirmRequired = true
		p.Steps = []string{"confirm", "start", "verify_running"}
	case "restart":
		if s.State != "running" {
			return Plan{}, errors.New("target is already stopped; request start explicitly")
		}
		p.ConfirmRequired = true
		p.Steps = []string{"confirm", "restart", "verify_running"}
	case "stop":
		if s.State == "stopped" {
			p.Steps = []string{"status"}
			break
		}
		if !slices.Contains(s.Actions, "start") {
			return Plan{}, errors.New("target has no registered recovery action")
		}
		p.ConfirmRequired = true
		p.RecoveryAction = "start"
		p.Steps = []string{"confirm", "arm_recovery", "stop", "verify_stopped"}
	}
	body, err := json.Marshal(p)
	if err != nil {
		return Plan{}, err
	}
	sum := sha256.Sum256(append([]byte("mcpshka.lifecycleplan/v1\x00"), body...))
	p.Digest = hex.EncodeToString(sum[:])
	return p, nil
}

// Verify recomputes the plan from a fresh trusted inventory before approval/use.
// Passing it is not proof of approval or of an armed durable recovery timer.
func Verify(p Plan, inventory Inventory) error {
	expected, err := Build(p.Request, inventory)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(expected, p) {
		return errors.New("lifecycle preview changed; obtain a new plan and approval")
	}
	return nil
}
