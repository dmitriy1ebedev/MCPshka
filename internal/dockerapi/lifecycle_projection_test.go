package dockerapi

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"mcpshka/internal/brokerdocker"
	"mcpshka/internal/lifecycleplan"
)

const lifecycleFixtureTemplate = "{{json .Id}}\n{{json .Name}}\n{{json .State.Status}}\n{{json .State.Running}}\n{{json .State.Paused}}\n{{json .State.Restarting}}\n{{json .State.Dead}}\n{{json .State.Pid}}\n{{json .RestartCount}}\n{{json .State.StartedAt}}\n{{json .State.FinishedAt}}"

func TestLifecycleProjectionUsesBrokerReadRegistryAndSingleSnapshot(t *testing.T) {
	name := "registered"
	if brokerdocker.LifecycleInspectTemplate != lifecycleFixtureTemplate {
		t.Fatal("approved projection changed")
	}
	args := []string{"inspect", "--format", brokerdocker.LifecycleInspectTemplate, name}
	if err := brokerdocker.Validate(brokerdocker.Scope{Read: []string{name}}, args); err != nil {
		t.Fatalf("registered target cannot be read: %v", err)
	}
	if err := brokerdocker.Validate(brokerdocker.Scope{Restart: []string{name}}, args); err == nil {
		t.Fatal("restart policy granted read authority")
	}
	scope := brokerdocker.Scope{Read: []string{name}}
	for _, denied := range [][]string{
		{"inspect", "--format", lifecycleFixtureTemplate, "different"},
		{"inspect", "--format", lifecycleFixtureTemplate + "\n{{json .Config.Env}}", name},
		{"stop", "--time", "10", name},
	} {
		if brokerdocker.Validate(scope, denied) == nil {
			t.Fatalf("unexpected authority: %q", denied)
		}
	}

	requests := 0
	id := strings.Repeat("a", 64)
	raw, ok := inspectWith(context.Background(), args, func(_ context.Context, path string) ([]byte, error) {
		requests++
		if path != "/containers/registered/json" {
			t.Fatalf("wrong GET path: %s", path)
		}
		return []byte(fmt.Sprintf(`{"Id":%q,"Name":"/registered","RestartCount":2,"State":{"Status":"running","Running":true,"Paused":false,"Restarting":false,"Dead":false,"Pid":51,"StartedAt":"2026-12-11T17:42:38Z","FinishedAt":"0001-01-01T00:00:00Z","Error":"private error"},"Config":{"Env":["SECRET=private config"]}}`, id)), nil
	})
	if !ok || requests != 1 {
		t.Fatalf("expected one typed snapshot, ok=%v calls=%d", ok, requests)
	}
	for _, private := range []string{"private error", "private config", "SECRET"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("unrelated data escaped projection")
		}
	}
	inv := lifecycleplan.NewDockerInventory(map[string]bool{name: false}, func(_ context.Context, n string) (lifecycleplan.DockerObservation, error) {
		if n != name {
			t.Fatalf("unexpected name: %s", n)
		}
		return brokerdocker.DecodeLifecycleInspection(raw)
	})
	ob, err := inv.Observe(context.Background(), lifecycleplan.Target{Kind: "docker", Name: name})
	if err != nil || ob.Identity != id || ob.State != "running" || len(ob.Actions) != 1 || ob.Actions[0] != "status" {
		t.Fatalf("wrong lifecycle observation: %+v %v", ob, err)
	}
	withoutDead := strings.Replace(string(raw), "\nfalse\n51", "\nnull\n51", 1)
	for _, bad := range []string{withoutDead, string(raw) + "null\n", strings.Repeat("a", 4097)} {
		if _, err := brokerdocker.DecodeLifecycleInspection([]byte(bad)); err == nil {
			t.Fatal("invalid projection accepted")
		}
	}

}
