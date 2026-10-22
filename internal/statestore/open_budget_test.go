package statestore

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestSchemaBudgetDoesNotExtendOrdinaryOperations(t *testing.T) {
	if operationTimeout != 5*time.Second || openTimeout != 30*time.Second {
		t.Fatal("unexpected SQLite budgets")
	}
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	// The same SQLite path must obey both the operation budget and an earlier caller deadline.
	if _, err := db.runOnceBudget(context.Background(), "SELECT 1;", time.Nanosecond); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("operation budget: %v", err)
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := db.runOnceBudget(ctx, "SELECT 1;", openTimeout); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller budget: %v", err)
	}
	out, err := db.runOnceBudget(context.Background(), "SELECT 1;", openTimeout)
	if err != nil || string(out) != "1\n" {
		t.Fatalf("schema query: %q %v", out, err)
	}
	if _, err := db.PutIfAbsent("budget/check", []byte("ok")); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(db.file); err != nil {
		t.Fatalf("reopen: %v", err)
	}
}
