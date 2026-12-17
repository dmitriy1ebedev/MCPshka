package candidateops

import (
	"context"
	"errors"
	"strings"
	"testing"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
)

type stopProbe struct {
	launch   string
	identity permitrecord.Identity
}

func (p *stopProbe) VerifyStopped(_ context.Context, launch string, identity permitrecord.Identity) error {
	p.launch, p.identity = launch, identity
	return nil
}

func TestVerifyOwnerStoppedChecksResultBeforeObserver(t *testing.T) {
	owner := candidateimage.CandidateOwner{
		Pin: permitrecord.Pin{
			PermitID:    strings.Repeat("a", 32),
			LeaseID:     strings.Repeat("b", 32),
			ExecutionID: strings.Repeat("c", 32),
			Generation:  1,
		},
		LaunchID:     strings.Repeat("d", 32),
		PermitCommit: strings.Repeat("e", 40),
	}
	identity := permitrecord.Identity{PID: 42, StartTicks: 7}
	snapshot := permitrecord.Snapshot{
		State:    "FENCED",
		Launches: []permitrecord.Launch{{ID: owner.LaunchID, State: "FENCED", Identity: &identity}},
		Result:   &permitrecord.ExecutionResult{State: "SUCCEEDED", LaunchID: strings.Repeat("f", 32)},
	}
	inspect := func(_ context.Context, pin permitrecord.Pin) (permitrecord.Snapshot, error) {
		if pin != owner.Pin {
			t.Fatalf("inspect pin = %+v, want %+v", pin, owner.Pin)
		}
		return snapshot, nil
	}
	ctx := context.Background()
	probe := &stopProbe{}
	if err := VerifyOwnerStopped(ctx, owner, inspect, probe); !errors.Is(err, failure.ErrHold) || probe.launch != "" {
		t.Fatalf("mismatched result reached stop verification for %q: %v", probe.launch, err)
	}
	snapshot.Result.LaunchID = owner.LaunchID
	if err := VerifyOwnerStopped(ctx, owner, inspect, probe); err != nil {
		t.Fatal(err)
	}
	if probe.launch != owner.LaunchID || probe.identity != identity {
		t.Fatalf("verified launch %q with identity %+v", probe.launch, probe.identity)
	}
}
