package executor

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/stalepermit"
	"mcpshka/internal/statestore"
)

func TestStalePermitReconciliationLeavesAuthorityHealthyAndClosed(t *testing.T) {
	ctx := context.Background()
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := New(db)
	pin := Pin{PermitID: strings.Repeat("a", 32), LeaseID: strings.Repeat("b", 32), ExecutionID: strings.Repeat("c", 32), Generation: 1}
	if err := c.Create(pin); err != nil {
		t.Fatal(err)
	}
	if err := c.Reserve(ctx, pin, strings.Repeat("d", 32)); err != nil {
		t.Fatal(err)
	}
	if err := c.change(ctx, pin, func(s *Snapshot) error { s.CreatedAt = time.Time{}; return nil }); err != nil {
		t.Fatal(err)
	}
	proof := func(context.Context, Snapshot, time.Time) error { return nil }
	now := time.Now()
	preview, err := stalepermit.Preview(ctx, db, c.read, now, proof)
	if err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() != 0 {
		if _, err := ReconcileStalePermitsAuthority(ctx, preview.Plan, "fake"); !errors.Is(err, ErrHold) {
			t.Fatal("unprivileged authority mutation", err)
		}
	}
	// The production controller uses its admission lock directory. This fixture
	// uses a private database and supplies its own lock boundary.
	withLock := func(_ context.Context, got Pin, fn func() error) error {
		if got != pin {
			t.Fatal("unexpected permit lock", got)
		}
		return fn()
	}
	result, err := stalepermit.Reconcile(ctx, db, c.read, withLock, preview.Plan, "admin-session:test:generation:1", proof)
	if err != nil || result.Reconciled != 1 {
		t.Fatal(result, err)
	}
	health, err := c.Health(ctx, now)
	if err != nil || health.State != "ok" {
		t.Fatal(health, err)
	}
	if err := c.Reserve(ctx, pin, strings.Repeat("e", 32)); !errors.Is(err, ErrHold) {
		t.Fatal("terminal permit relaunched", err)
	}
}
