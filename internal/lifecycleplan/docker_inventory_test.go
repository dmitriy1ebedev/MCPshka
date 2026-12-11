package lifecycleplan

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func dockerFixture() DockerObservation {
	return DockerObservation{ID: strings.Repeat("a", 64), Name: "/registered", Status: "running",
		Running: true, PID: 41, StartedAt: "2026-12-11T17:42:38.000000001Z", FinishedAt: "0001-01-01T00:00:00Z"}
}

func TestDockerInventoryReadsOnlyRegisteredExactTarget(t *testing.T) {
	registry := map[string]bool{"registered": true}
	calls := 0
	inv := NewDockerInventory(registry, func(_ context.Context, name string) (DockerObservation, error) {
		calls++
		if name != "registered" {
			t.Fatalf("unexpected inspection: %q", name)
		}
		return dockerFixture(), nil
	})
	registry["new"] = false
	for _, target := range []Target{{"docker", "new"}, {"docker", "REGISTERED"}, {"systemd", "registered"}, {"docker", "--help"}} {
		if _, err := inv.Observe(context.Background(), target); err == nil {
			t.Fatal("accepted unknown target")
		}
	}
	if calls != 0 {
		t.Fatal("unregistered targets reached backend")
	}
	target := Target{"docker", "registered"}
	got, err := inv.Observe(context.Background(), target)
	if err != nil {
		t.Fatal(err)
	}
	if got.Identity != strings.Repeat("a", 64) || got.State != "running" || !got.ControlPath || calls != 1 {
		t.Fatalf("wrong observation: %+v", got)
	}
	records := Inventory{target: got}
	for _, request := range []Request{{target, "start", 0}, {target, "restart", 0}, {target, "stop", 90}} {
		if _, err := Build(request, records); err == nil {
			t.Fatal("read-only adapter granted action")
		}
	}
	if _, err := Build(Request{target, "status", 0}, records); err != nil {
		t.Fatal(err)
	}
}

func TestDockerInventoryFencesInstanceAndGeneration(t *testing.T) {
	obs := dockerFixture()
	target := Target{"docker", "registered"}
	inv := NewDockerInventory(map[string]bool{"registered": false}, func(context.Context, string) (DockerObservation, error) { return obs, nil })
	take := func() Record {
		t.Helper()
		r, err := inv.Observe(context.Background(), target)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	original := take()
	obs.StartedAt = "2026-12-11T18:42:38.000000001+01:00"
	if original.Generation != take().Generation {
		t.Fatal("equivalent timestamp changed generation")
	}
	obs.RestartCount++
	if original.Generation == take().Generation {
		t.Fatal("restart count did not fence")
	}
	obs.RestartCount--
	obs.PID++
	if original.Generation == take().Generation {
		t.Fatal("PID did not fence")
	}
	obs.PID--
	obs.StartedAt = "2026-12-11T17:42:38.000000002Z"
	if original.Generation == take().Generation {
		t.Fatal("nanosecond boot change did not fence")
	}
	obs = dockerFixture()
	obs.ID = strings.Repeat("b", 64)
	if original.Identity == take().Identity {
		t.Fatal("replacement identity collapsed")
	}
	obs = dockerFixture()
	obs.Status, obs.Running, obs.PID = "exited", false, 0
	obs.FinishedAt = "2026-12-11T17:45:00Z"
	if stopped := take(); stopped.State != "stopped" || stopped.Generation == original.Generation {
		t.Fatalf("bad stop observation: %+v", stopped)
	}
}

func TestDockerInventoryRejectsAmbiguousSnapshots(t *testing.T) {
	target := Target{"docker", "registered"}
	for _, tc := range []struct {
		name   string
		change func(*DockerObservation)
	}{
		{"short id", func(o *DockerObservation) { o.ID = o.ID[:12] }},
		{"wrong name", func(o *DockerObservation) { o.Name = "/another" }},
		{"restarting", func(o *DockerObservation) { o.Restarting = true }},
		{"paused", func(o *DockerObservation) { o.Paused = true }},
		{"dead", func(o *DockerObservation) { o.Dead = true }},
		{"contradictory", func(o *DockerObservation) { o.Running = false }},
		{"negative restart count", func(o *DockerObservation) { o.RestartCount = -1 }},
		{"missing started", func(o *DockerObservation) { o.StartedAt = "" }},
		{"missing finished", func(o *DockerObservation) { o.FinishedAt = "" }},
		{"exit with active pid", func(o *DockerObservation) { o.Status, o.Running = "exited", false }},
		{"running without pid", func(o *DockerObservation) { o.PID = 0 }},
		{"running with later finish", func(o *DockerObservation) { o.FinishedAt = "2026-12-11T17:45:00Z" }},
		{"created", func(o *DockerObservation) { o.Status, o.Running, o.PID = "created", false, 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := dockerFixture()
			tc.change(&o)
			inv := NewDockerInventory(map[string]bool{"registered": false}, func(context.Context, string) (DockerObservation, error) { return o, nil })
			if _, err := inv.Observe(context.Background(), target); err == nil {
				t.Fatal("ambiguous snapshot accepted")
			}
		})
	}
	inv := NewDockerInventory(map[string]bool{"registered": false}, func(context.Context, string) (DockerObservation, error) {
		return DockerObservation{}, errors.New("private backend content")
	})
	if _, err := inv.Observe(context.Background(), target); err == nil || strings.Contains(err.Error(), "private backend") {
		t.Fatalf("backend observation failed unsafely: %v", err)
	}
}
