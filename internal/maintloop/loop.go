package maintloop

import (
	"context"
	"time"
)

// Throttle repeats an unchanged error at most every five minutes and
// re-arms after a successful sweep (observe receives nil then).
func Throttle(report func(error)) func(error) {
	lastError := ""
	nextReport := time.Time{}
	return func(err error) {
		if err == nil {
			lastError = ""
			return
		}
		if report != nil && (err.Error() != lastError || !time.Now().Before(nextReport)) {
			report(err)
			lastError = err.Error()
			nextReport = time.Now().Add(5 * time.Minute)
		}
	}
}

// Run sweeps with a bounded budget and hands every sweep's
// outcome (nil on success) to observe; cancellation is never reported.
func Run(ctx context.Context, interval, budget time.Duration, maintain func(context.Context, string) (string, error), observe func(error)) {
	cursor := ""
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		sweep, cancel := context.WithTimeout(ctx, budget)
		next, err := maintain(sweep, cursor)
		cancel()
		cursor = next
		if ctx.Err() == nil && observe != nil {
			observe(err)
		}
		timer.Reset(interval)
	}
}
