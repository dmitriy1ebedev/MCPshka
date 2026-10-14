package executor

import (
	"context"
	"errors"
	"mcpshka/internal/statestore"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadonlyMaintenanceDoesNotCloseLiveWorker(t *testing.T) {
	ctx := context.Background()
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := New(db)
	p := Pin{PermitID: strings.Repeat("a", 32), LeaseID: strings.Repeat("b", 32), ExecutionID: strings.Repeat("c", 32), Generation: 1}
	id := strings.Repeat("d", 32)
	i := Identity{BootID: "433f15c2-05e7-40dd-855e-d82b4c8d7e7f", InvocationID: strings.Repeat("f", 32), Cgroup: "/system.slice/mcpshka-executor-" + id + ".service", CgroupDevice: 1, CgroupInode: 2, PID: 3, StartTicks: 4}
	for _, err := range []error{c.Create(p), c.Reserve(ctx, p, id), c.Register(ctx, p, id, i)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	m := Manifest{Purpose: "project-test-v1", Pin: p, Runs: map[string]RunSpec{id: {Profile: "project-test-v1"}}}
	b := &recoverFenceBackend{}
	lockCalls := 0
	lock := func(ctx context.Context, p Pin, fn func() error) error { lockCalls++; return fn() }
	if err := c.maintainReadonlyPermit(ctx, m, b, lock); !errors.Is(err, ErrHold) {
		t.Fatalf("live worker accepted: %v", err)
	}
	s, err := c.Inspect(ctx, p)
	if err != nil || s.State != "ACTIVE" || lockCalls != 0 || b.stops != 0 {
		t.Fatalf("live writer modified: %+v %v", s, err)
	}
	b.stopped = true
	if err := c.maintainReadonlyPermit(ctx, m, b, lock); err != nil {
		t.Fatal(err)
	}
	s, err = c.Inspect(ctx, p)
	if err != nil || s.State != "FENCED" || s.Result != nil || lockCalls != 1 || b.stops != 0 {
		t.Fatalf("cold recovery invented result: %+v %v", s, err)
	}
	before := b.observations
	if err := New(db).maintainReadonlyPermit(ctx, m, b, lock); err != nil {
		t.Fatal(err)
	}
	if b.observations != before || lockCalls != 1 {
		t.Fatal("completed sweep replayed")
	}
}

func TestReadonlyMaintenanceRejectsForeignPurposeAndLaunch(t *testing.T) {
	c := New(nil)
	b := &recoverFenceBackend{stopped: true}
	for _, m := range []Manifest{{Purpose: "integration-v1"}, {Purpose: "project-test-v1", Runs: map[string]RunSpec{}}} {
		if err := c.maintainReadonlyPermit(context.Background(), m, b, nil); !errors.Is(err, ErrHold) {
			t.Fatal("unsealed or foreign runtime accepted")
		}
	}
	if b.observations != 0 || b.stops != 0 {
		t.Fatal("foreign identity observed")
	}
}
