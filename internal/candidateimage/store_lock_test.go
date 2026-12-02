package candidateimage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"mcpshka/internal/failure"
)

func TestCandidateStoreLockSerializesIndependentCallers(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Geteuid())
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		done <- WithStoreLock(ctx, parent, uid, func() error {
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var calls atomic.Int32
	wait, stop := context.WithTimeout(ctx, 100*time.Millisecond)
	err := WithStoreLock(wait, parent, uid, func() error { calls.Add(1); return nil })
	stop()
	close(release)
	if first := <-done; first != nil {
		t.Fatal(first)
	}
	if !errors.Is(err, context.DeadlineExceeded) || calls.Load() != 0 {
		t.Fatalf("concurrent caller entered: %v calls=%d", err, calls.Load())
	}
	if err := WithStoreLock(ctx, parent, uid, func() error { calls.Add(1); return nil }); err != nil || calls.Load() != 1 {
		t.Fatalf("lock not released: %v calls=%d", err, calls.Load())
	}
}

func TestCandidateStoreLockRejectsSymlink(t *testing.T) {
	parent := t.TempDir()
	if err := os.Chmod(parent, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(parent, "foreign"), filepath.Join(parent, ".store.lock")); err != nil {
		t.Fatal(err)
	}
	if err := WithStoreLock(context.Background(), parent, uint32(os.Geteuid()), func() error { t.Fatal("unsafe lock accepted"); return nil }); !errors.Is(err, failure.ErrHold) {
		t.Fatal(err)
	}
}
