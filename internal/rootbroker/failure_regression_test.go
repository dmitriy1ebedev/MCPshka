package rootbroker

import (
	"context"
	"errors"
	"mcpshka/internal/executor"
	"mcpshka/internal/failure"
	"testing"
	"time"
)

func TestModulePrepareContextBeforeDispatch(t *testing.T) {
	for _, tc := range []struct {
		name     string
		timeout  time.Duration
		cancel   bool
		class    failure.Class
		sentinel error
	}{
		{"deadline", -time.Second, false, failure.Deadline, context.DeadlineExceeded},
		{"canceled", time.Minute, true, failure.Transient, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), tc.timeout)
			defer cancel()
			if tc.cancel {
				cancel()
			}
			// No arguments or unit: cancellation must return before reading or dispatching.
			_, err := startModulePrepare(ctx, nil, "", nil)
			e := failure.Details(err)
			if e == nil || e.Class != tc.class || e.BudgetMillis == nil || e.Deadline == "" || !errors.Is(err, tc.sentinel) || !errors.Is(err, executor.ErrHold) {
				t.Fatalf("context lost: %v", err)
			}
			if tc.cancel && *e.BudgetMillis < 59000 {
				t.Fatalf("budget lost: %v", err)
			}
		})
	}
}
