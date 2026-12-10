package browserruntime

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mcpshka/internal/browser"
	"mcpshka/internal/browserjob"
	"mcpshka/internal/jobs"
	"mcpshka/internal/trust"
)

func fixture(t *testing.T, status browserjob.Status, res browser.Result) (*Runtime, json.RawMessage, *int) {
	t.Helper()
	reads := 0
	r := &Runtime{
		call: func(_ context.Context, family string, args ...string) ([]byte, error) {
			if family != "browser-job" || strings.Join(args, " ") != "status 0123456789abcdef" {
				t.Fatalf("unexpected broker call: %s %q", family, args)
			}
			return json.Marshal(status)
		},
		read: func(id, pin string) (browser.Result, error) {
			reads++
			if id != "0123456789abcdef" || pin != strings.Repeat("a", 64) {
				t.Fatal("result read with wrong binding")
			}
			return res, nil
		},
	}
	raw, err := json.Marshal(binding{Kind: runtimeName, Request: browserjob.Request{ID: "0123456789abcdef", SHA256: strings.Repeat("a", 64), TimeoutSeconds: 40}})
	if err != nil {
		t.Fatal(err)
	}
	return r, raw, &reads
}

func TestObserveNeverTrustsResultWithoutReleasedUnit(t *testing.T) {
	zero := 0
	r, raw, reads := fixture(t, browserjob.Status{State: "done", ExitCode: &zero}, browser.Result{State: "done"})
	got, err := r.Observe(raw, false)
	if err != nil || got.State != jobs.Unknown || got.ResourcesReleased || *reads != 0 {
		t.Fatalf("unverified completion accepted: %+v %v, reads=%d", got, err, *reads)
	}
}

func TestObserveReturnsPinnedResultOnlyForMatchingExit(t *testing.T) {
	zero := 0
	for _, st := range []string{"done", "blocked"} {
		res := browser.Result{ID: "0123456789abcdef", State: st, Trust: trust.Untrusted, Text: "example"}
		r, raw, _ := fixture(t, browserjob.Status{State: "done", ExitCode: &zero, ResourcesReleased: true}, res)
		got, err := r.Observe(raw, false)
		if st == "done" {
			if err != nil || got.State != jobs.Done || !strings.Contains(got.Output, "example") {
				t.Fatalf("result lost: %+v %v", got, err)
			}
		} else if err == nil || got.State == jobs.Done {
			t.Fatalf("contradictory result accepted as success: %+v %v", got, err)
		}
	}
}

func TestObserveDoesNotReadForeignBinding(t *testing.T) {
	r, _, _ := fixture(t, browserjob.Status{}, browser.Result{})
	if _, err := r.Observe(json.RawMessage(`{"kind":"mcpshka-workbench/v1","root":"/root/repos"}`), false); err == nil {
		t.Fatal("foreign workbench binding accepted by browser runtime")
	}
}

func TestObserveCancelDoesNotFabricateTerminalState(t *testing.T) {
	r, raw, reads := fixture(t, browserjob.Status{}, browser.Result{})
	steps := []string{"status", "cancel"}
	r.call = func(_ context.Context, family string, args ...string) ([]byte, error) {
		if family != "browser-job" || len(steps) == 0 || len(args) != 2 || args[0] != steps[0] || args[1] != "0123456789abcdef" {
			t.Fatalf("unexpected broker call: %s %q", family, args)
		}
		steps = steps[1:]
		if args[0] == "status" {
			return json.Marshal(browserjob.Status{State: "running"})
		}
		return json.Marshal(browserjob.Status{State: "cancelling"})
	}
	got, err := r.Observe(raw, true)
	if err != nil || got.State != jobs.Cancelling || got.ResourcesReleased || *reads != 0 || len(steps) != 0 {
		t.Fatalf("cancel incorrectly treated as terminal: %+v %v", got, err)
	}
}

func TestMatchOnlyPinnedInternalCommand(t *testing.T) {
	r := New()
	spec := browser.StateDir + "/specs/0123456789abcdef.json"
	pin := strings.Repeat("a", 64)
	if !r.Match(browserjob.WorkerExecutable, []string{"browser-run", spec, pin}, "") {
		t.Fatal("exact browser binding rejected")
	}
	for _, args := range [][]string{
		{"browser-run", spec},
		{"browser-run", "/tmp/0123456789abcdef.json", pin},
		{"browser-run", browser.StateDir + "/specs/../specs/0123456789abcdef.json", pin},
		{"browser-run", spec, "different"},
	} {
		if r.Match(browserjob.WorkerExecutable, args, "") {
			t.Fatalf("unsafe argv selected browser runtime: %v", args)
		}
	}
}
