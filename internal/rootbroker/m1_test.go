package rootbroker

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestRoadmapGoalContract(t *testing.T) {
	goal := base64.RawURLEncoding.EncodeToString([]byte("fix arbitrary task\nwith rules"))
	args := []string{"roadmap-run", strings.Repeat("a", 32), "owner", "/root/repos/example", "1", "8", goal, "agents:codex"}
	if err := validateRoadmapRun(args); err != nil {
		t.Fatal(err)
	}
	got := roadmapRunServiceArgs(args, "example-run")
	if got[len(got)-2] != goal || got[len(got)-1] != "agents:codex" {
		t.Fatal("goal not passed to runner")
	}
	for _, bad := range []string{"!invalid", base64.RawURLEncoding.EncodeToString([]byte("\x00")), base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("x", 3073)))} {
		args[6] = bad
		if validateRoadmapRun(args) == nil {
			t.Fatal("invalid goal accepted")
		}
	}
}
