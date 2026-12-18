package lifecycleplan

import "testing"

var docker = Inventory{
	{Kind: "docker", Name: "mosquitto"}: {
		Identity:   "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		Generation: "2026-12-11T16:10:56Z", State: "running",
		Actions: []string{"status", "start", "stop", "restart"},
	},
}

func TestTimedStopNeedsRecoveryBeforeMutation(t *testing.T) {
	r := Request{Target: Target{Kind: "docker", Name: "mosquitto"}, Action: "stop", RecoverySeconds: 180}
	p, err := Build(r, docker)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Steps) != 4 || p.Steps[0] != "confirm" || p.Steps[1] != "arm_recovery" || p.Steps[2] != "stop" || p.Steps[3] != "verify_stopped" {
		t.Fatalf("unsafe order: %+v", p)
	}
	if p.RecoveryAction != "start" || p.Digest == "" || !p.ConfirmRequired {
		t.Fatalf("missing recovery/approval: %+v", p)
	}
	for _, seconds := range []int{0, -1, 1, 29, 301} {
		r.RecoverySeconds = seconds
		if _, err := Build(r, docker); err == nil {
			t.Fatalf("admitted stop with %d seconds", seconds)
		}
	}
}

func TestNoopDoesNotWakePreviouslyStoppedTarget(t *testing.T) {
	target := Target{Kind: "systemd", Name: "automation.service"}
	state := Record{Identity: docker[Target{Kind: "docker", Name: "mosquitto"}].Identity, Generation: "inactive-1", State: "stopped", Actions: []string{"stop", "start"}}
	p, err := Build(Request{Target: target, Action: "stop", RecoverySeconds: 60}, Inventory{target: state})
	if err != nil || len(p.Steps) != 1 || p.Steps[0] != "status" || p.ConfirmRequired || p.RecoveryAction != "" {
		t.Fatalf("no-op must not arm a future start: %+v %v", p, err)
	}
}

func TestBlocksUnregisteredProtectedAndDriftedTargets(t *testing.T) {
	target := Target{Kind: "docker", Name: "mosquitto"}
	r := Request{Target: target, Action: "restart"}
	if _, err := Build(r, nil); err == nil {
		t.Fatal("unregistered target admitted")
	}
	state := docker[target]
	state.ControlPath = true
	if _, err := Build(r, Inventory{target: state}); err == nil {
		t.Fatal("control-path mutation admitted")
	}
	r.Action = "status"
	if _, err := Build(r, Inventory{target: state}); err != nil {
		t.Fatal("read-only status should remain available", err)
	}
	r.Action = "restart"
	state = docker[target]
	if p, err := Build(r, docker); err != nil {
		t.Fatal(err)
	} else {
		state.Generation = "replacement"
		if err := Verify(p, Inventory{target: state}); err == nil {
			t.Fatal("approved plan survived identity/generation drift")
		}
		p.Steps[0] = "restart"
		if err := Verify(p, docker); err == nil {
			t.Fatal("mutated plan accepted")
		}
	}
}

func TestStartRestartAndStatusUseOneRegisteredPolicy(t *testing.T) {
	target := Target{Kind: "systemd", Name: "automation.service"}
	state := Record{Identity: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Generation: "1", State: "stopped", Actions: []string{"status", "start", "restart"}}
	p, err := Build(Request{Target: target, Action: "start"}, Inventory{target: state})
	if err != nil || !p.ConfirmRequired || len(p.Steps) != 3 || p.Steps[1] != "start" || p.Steps[2] != "verify_running" {
		t.Fatalf("bad start plan: %+v %v", p, err)
	}
	if _, err := Build(Request{Target: target, Action: "restart"}, Inventory{target: state}); err == nil {
		t.Fatal("restart of stopped target must not silently become start")
	}
	p, err = Build(Request{Target: target, Action: "status"}, Inventory{target: state})
	if err != nil || p.ConfirmRequired || len(p.Steps) != 1 || p.Steps[0] != "status" {
		t.Fatalf("bad status plan: %+v %v", p, err)
	}
}

func TestTimedStopRequiresRegisteredReturn(t *testing.T) {
	target := Target{Kind: "docker", Name: "mosquitto"}
	state := docker[target]
	state.Actions = []string{"status", "stop"}
	if _, err := Build(Request{Target: target, Action: "stop", RecoverySeconds: 30}, Inventory{target: state}); err == nil {
		t.Fatal("stop admitted without registered start recovery")
	}
	state.Actions = []string{"status", "stop", "start"}
	p, err := Build(Request{Target: target, Action: "stop", RecoverySeconds: 30}, Inventory{target: state})
	if err != nil {
		t.Fatal(err)
	}
	p.Request.RecoverySeconds++
	if Verify(p, Inventory{target: state}) == nil {
		t.Fatal("approved digest survived a changed timeout")
	}
}
