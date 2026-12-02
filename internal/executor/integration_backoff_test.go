package executor

import (
	"errors"
	"testing"
	"time"
)

// 02.12: stuck launches re-walked the protected .git tree every 30 s.
func TestIntegrationBackoffDoublesAndResets(t *testing.T) {
	const p = "backoff-test-permit"
	t.Cleanup(func() { integrationBackoff.Delete(p) })
	noteIntegrationOutcome(p, ErrHold)
	v, _ := integrationBackoff.Load(p)
	if w := v.(integrationWait); w.wait != integrationBackoffMin || !w.next.After(time.Now()) {
		t.Fatalf("first hold: %+v", w)
	}
	for i := 0; i < 10; i++ {
		noteIntegrationOutcome(p, errors.New("x"))
	}
	v, _ = integrationBackoff.Load(p)
	if w := v.(integrationWait); w.wait != integrationBackoffMax {
		t.Fatalf("wait not capped: %v", w.wait)
	}
	noteIntegrationOutcome(p, nil)
	if _, ok := integrationBackoff.Load(p); ok {
		t.Fatal("live progress must clear the backoff")
	}
}
