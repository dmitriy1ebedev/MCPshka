package lifecycleplan

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

type fakeExec struct {
	reads                                                     int
	events                                                    []string
	initial, final                                            Inventory
	now                                                       time.Time
	reject, missingTimer, staleTimer, applyError, finishError bool
	digest                                                    string
	last                                                      Effect
}

func (f *fakeExec) Observe(_ context.Context, _ Target) (Inventory, error) {
	f.reads++
	f.events = append(f.events, "observe")
	if f.reads > 2 {
		return f.final, nil
	}
	return f.initial, nil
}
func (f *fakeExec) Claim(_ context.Context, p Plan, ref string) (string, error) {
	f.events = append(f.events, "claim")
	f.digest = p.Digest
	if f.reject || ref != "owner-grant" {
		return "", errors.New("owner approval required")
	}
	return "single-claim", nil
}
func (f *fakeExec) ArmRecovery(_ context.Context, _ Plan, _ string) error {
	f.events = append(f.events, "arm")
	return nil
}
func (f *fakeExec) Recovery(_ context.Context, _ Plan, _ string) (RecoveryProof, error) {
	f.events = append(f.events, "proof")
	if f.missingTimer {
		return RecoveryProof{}, errors.New("timer not armed")
	}
	deadline := f.now.Add(60 * time.Second)
	if f.staleTimer {
		deadline = f.now.Add(2 * time.Second)
	}
	return RecoveryProof{PlanDigest: f.digest, Deadline: deadline, Armed: true}, nil
}
func (f *fakeExec) Apply(_ context.Context, _ Plan, _ string, _ RecoveryProof) error {
	f.events = append(f.events, "apply")
	if f.applyError {
		return errors.New("dispatch outcome unknown")
	}
	return nil
}
func (f *fakeExec) Finish(_ string, e Effect) error {
	f.events = append(f.events, "finish")
	f.last = e
	if f.finishError {
		return errors.New("journal unavailable")
	}
	return nil
}

func stopFixture(t *testing.T) (Plan, *fakeExec) {
	t.Helper()
	target := Target{Kind: "docker", Name: "mosquitto"}
	plan, err := Build(Request{Target: target, Action: "stop", RecoverySeconds: 60}, docker)
	if err != nil {
		t.Fatal(err)
	}
	state := docker[target]
	state.State, state.Generation = "stopped", "after"
	return plan, &fakeExec{now: time.Unix(1000, 0), initial: docker, final: Inventory{target: state}}
}

func TestExecutionArmsAndObservesBeforeStop(t *testing.T) {
	p, f := stopFixture(t)
	got, err := execute(context.Background(), p, "owner-grant", f, func() time.Time { return f.now })
	want := []string{"claim", "observe", "arm", "proof", "observe", "apply", "observe", "finish"}
	if err != nil || got != Verified || f.last != Verified || !slices.Equal(f.events, want) {
		t.Fatalf("%s %v events=%v", got, err, f.events)
	}
}

func TestExecutionStopsBeforeDispatchOnMissingAuthorityOrTimer(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*fakeExec)
	}{
		{"approval", func(f *fakeExec) { f.reject = true }},
		{"timer", func(f *fakeExec) { f.missingTimer = true }},
		{"deadline", func(f *fakeExec) { f.staleTimer = true }},
		{"drift", func(f *fakeExec) {
			target := Target{Kind: "docker", Name: "mosquitto"}
			s := docker[target]
			s.Generation = "replaced"
			f.initial = Inventory{target: s}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := stopFixture(t)
			tc.setup(f)
			got, err := execute(context.Background(), p, "owner-grant", f, func() time.Time { return f.now })
			if got != NotDispatched || err == nil || slices.Contains(f.events, "apply") {
				t.Fatalf("%s %v events=%v", got, err, f.events)
			}
		})
	}
}

func TestExecutionDoesNotClaimStatusOrReplayAnUnknownEffect(t *testing.T) {
	p, f := stopFixture(t)
	f.applyError = true
	got, err := execute(context.Background(), p, "owner-grant", f, func() time.Time { return f.now })
	if got != Unknown || err == nil || f.last != Unknown {
		t.Fatalf("%s %v %v", got, err, f.events)
	}
	p, err = Build(Request{Target: p.Request.Target, Action: "status"}, docker)
	if err != nil {
		t.Fatal(err)
	}
	f.events, f.reads = nil, 0
	got, err = execute(context.Background(), p, "", f, func() time.Time { return f.now })
	if got != Observed || err != nil || !slices.Equal(f.events, []string{"observe"}) {
		t.Fatalf("%s %v %v", got, err, f.events)
	}
}

func TestExecutionCancellationOrLostJournalDoesNotReportSuccess(t *testing.T) {
	p, f := stopFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err := execute(ctx, p, "owner-grant", f, func() time.Time { return f.now })
	if got != NotDispatched || err == nil || slices.Contains(f.events, "apply") {
		t.Fatalf("%s %v %v", got, err, f.events)
	}
	p, f = stopFixture(t)
	f.finishError = true
	got, err = execute(context.Background(), p, "owner-grant", f, func() time.Time { return f.now })
	if got != Unknown || err == nil {
		t.Fatalf("journal loss reported as successful: %s %v", got, err)
	}
}
