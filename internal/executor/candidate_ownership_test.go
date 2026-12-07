package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type candidateStoppedProbe struct {
	calls int
	deny  bool
}

func (p *candidateStoppedProbe) VerifyStopped(context.Context, string, Identity) error {
	p.calls++
	if p.deny {
		return ErrHold
	}
	return nil
}

func candidateOwnerFixture(t *testing.T) (*Controller, string, CandidateOwner) {
	t.Helper()
	c, parent := protectedBirthFixture(t)
	parent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	pin := Pin{PermitID: strings.Repeat("a", 32), LeaseID: strings.Repeat("b", 32), ExecutionID: strings.Repeat("c", 32), Generation: 1}
	launch := strings.Repeat("d", 32)
	identity := Identity{BootID: "433f15c2-05e7-40dd-855e-d82b4c8d7e7f", InvocationID: strings.Repeat("f", 32), Cgroup: "/system.slice/mcpshka-executor-" + launch + ".service", CgroupDevice: 1, CgroupInode: 2, PID: 3, StartTicks: 4}
	ctx := context.Background()
	for _, err := range []error{c.Create(pin), c.Reserve(ctx, pin, launch), c.Register(ctx, pin, launch, identity)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := c.recordResult(ctx, ExecutionResult{Pin: pin, LaunchID: launch, Identity: identity, ExitCode: 0, ObservedAt: time.Now().UTC(), State: "EXITED_UNFENCED", Trust: "UNTRUSTED"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Fence(ctx, pin, &fenceStub{}); err != nil {
		t.Fatal(err)
	}
	return c, parent, CandidateOwner{Pin: pin, LaunchID: launch, PermitCommit: strings.Repeat("e", 40)}
}

func TestCandidateOwnerStoppedRejectsWrongGeneration(t *testing.T) {
	c, _, owner := candidateOwnerFixture(t)
	ctx := context.Background()
	probe := &candidateStoppedProbe{}
	if err := c.candidateOwnerStopped(ctx, owner, probe); err != nil {
		t.Fatal(err)
	}
	owner.Pin.Generation++
	if err := c.candidateOwnerStopped(ctx, owner, probe); !errors.Is(err, ErrHold) || probe.calls != 1 {
		t.Fatal("wrong generation reached stop verification", err, probe.calls)
	}
}
