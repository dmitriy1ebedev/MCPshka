package workflow

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/evidence"
	"mcpshka/internal/gitops"
	"mcpshka/internal/mission"
)

func TestBoundMissionWaitsForAcceptanceAndResumesFromColdOutbox(t *testing.T) {
	e, m, root, sha := canary(t, "")
	git := gitops.New(m.Policy())
	accepted := false
	object := func(v any) map[string]any {
		raw, _ := json.Marshal(v)
		out := map[string]any{}
		json.Unmarshal(raw, &out)
		return out
	}
	call := func(ctx context.Context, name string, args map[string]any) (map[string]any, error) {
		switch name {
		case "capabilities_bootstrap":
			return map[string]any{"revision": strings.Repeat("a", 64)}, nil
		case "tool_resolve":
			return map[string]any{"code": "OK", "revision": strings.Repeat("a", 64), "candidates": []any{map[string]any{"name": args["goal"], "permission_granted": true, "input_schema": map[string]any{"type": "object"}}}}, nil
		case "capability_preflight":
			return map[string]any{"verdict": "ready"}, nil
		case "workflow_status":
			r, err := e.Get("linked-run")
			return object(r), err
		case "acceptance_status":
			head, _ := git.Revision(root)
			tree, _ := git.Tree(root)
			inputs := evidence.Inputs{Head: head, Tree: tree}
			state := "MISSING"
			if accepted {
				state = "PASS"
			}
			return object(mission.Acceptance{Done: accepted, Inputs: inputs, Gates: []evidence.GateState{{Gate: "engineering", State: state, Record: &evidence.Record{Result: state, Inputs: inputs}}}}), nil
		default:
			t.Fatal("unexpected mission effect", name)
			return nil, nil
		}
	}
	controller := mission.NewController(m.Database(), git, call)
	e.OnTerminal = controller.WorkflowCompleted
	if _, err := e.Start(root, "release", "linked-run", sha, "P7"); err != nil {
		t.Fatal(err)
	}
	s, err := controller.Start(context.Background(), mission.StartInput{Plan: mission.Plan{Path: root, Goal: "complete P7", Mode: "CLOSE_STEP", Step: "P7", WorkflowID: "linked-run"}, IdempotencyKey: "original-mission"})
	if err != nil || s.State == "DONE" {
		t.Fatal(s, err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		r, err := e.Tick("linked-run")
		if r.State == "done" {
			if err == nil {
				t.Fatal("unproven acceptance discarded durable completion")
			}
			break
		}
		if err != nil || time.Now().After(deadline) {
			t.Fatal("workflow did not finish", r, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	before, _ := os.ReadFile(filepath.Join(root, "events"))
	// This separate fixture gate models reviewed committed evidence arriving later.
	for _, args := range [][]string{{"add", "events"}, {"-c", "user.name=Gate", "-c", "user.email=gate@localhost", "commit", "-qm", "accepted fixture"}} {
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("gate commit: %v %s", err, out)
		}
	}
	accepted = true
	cold := New(m)
	controller = mission.NewController(m.Database(), git, call)
	cold.OnTerminal = controller.WorkflowCompleted
	if err := cold.Maintain(); err != nil {
		t.Fatal(err)
	}
	final, err := controller.Status(context.Background(), s.ID)
	if err != nil || final.State != "DONE" || final.LastProven == nil {
		t.Fatal("accepted mission not resumed automatically", final, err)
	}
	after, _ := os.ReadFile(filepath.Join(root, "events"))
	if string(before) != string(after) {
		t.Fatal("acceptance retry launched another stage")
	}
}
