package agents

import (
	"context"
	"errors"
	"testing"
)

func TestAttemptSettledRetriesSlowProbe(t *testing.T) {
	calls := 0
	slow := func(context.Context, string) (bool, error) {
		calls++
		if calls < 3 {
			return false, context.DeadlineExceeded
		}
		return true, nil
	}
	if !attemptSettled(context.Background(), "0123456789abcdef", slow, 0) || calls != 3 {
		t.Fatal("slow probe not retried", calls)
	}
	calls = 0
	live := func(context.Context, string) (bool, error) { calls++; return false, nil }
	if attemptSettled(context.Background(), "0123456789abcdef", live, 0) || calls != 6 {
		t.Fatal("live unit reported ended", calls)
	}
	broken := func(context.Context, string) (bool, error) { return false, errors.New("bus") }
	if attemptSettled(context.Background(), "0123456789abcdef", broken, 0) {
		t.Fatal("unanswered probe reported ended")
	}
}
