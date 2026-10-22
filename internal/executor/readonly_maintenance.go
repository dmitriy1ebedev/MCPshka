package executor

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// MaintainReadonlyWorkers reconciles only sealed, root-prepared committed test
// workers. It cannot prepare/launch code, approve integration, stop a live unit,
// release a project lease, or manufacture an exit result. The cursor is just
// fair scan position: losing it never authorizes repeating an external effect.
func MaintainReadonlyWorkers(ctx context.Context, after string) (string, error) {
	if err := ctx.Err(); err != nil {
		return after, err
	}
	c, err := OpenAuthority()
	if err != nil {
		return after, err
	}
	keys, err := c.db.ListPage(ctx, "executor/permits/", after, 4)
	if err != nil {
		return after, err
	}
	if len(keys) == 0 && after != "" {
		keys, err = c.db.ListPage(ctx, "executor/permits/", "", 4)
		if err != nil {
			return after, err
		}
	}
	if len(keys) == 0 {
		return "", nil
	}
	var failed error
	for _, k := range keys {
		if err := ctx.Err(); err != nil {
			return after, err
		}
		after = k
		id := strings.TrimSuffix(strings.TrimPrefix(k, "executor/permits/"), ".json")
		if !idPattern.MatchString(id) {
			failed = ErrHold
			continue
		}
		raw, err := c.db.GetContext(ctx, k)
		var stored Snapshot
		if err != nil || len(raw) > 8192 || json.Unmarshal(raw, &stored) != nil || stored.Pin.PermitID != id {
			failed = ErrHold
			continue
		}
		if stored.State == "FENCED" {
			continue
		}
		m, err := readManifest(id)
		if err != nil {
			failed = ErrHold
			continue
		}
		if !integrationTestPurpose(m.Purpose) && m.Purpose != LocalReleasePurpose {
			continue
		}
		err = c.maintainReadonlyPermit(ctx, m, SystemdFence{}, c.WithPermitLock)
		if err != nil && !errors.Is(err, ErrHold) {
			failed = err
		}
	}
	return after, failed
}

func (c *Controller) maintainReadonlyPermit(ctx context.Context, m Manifest, b FenceBackend, lock func(context.Context, Pin, func() error) error) error {
	if (!integrationTestPurpose(m.Purpose) && m.Purpose != LocalReleasePurpose) || len(m.Runs) != 1 || lock == nil {
		return ErrHold
	}
	s, err := c.Inspect(ctx, m.Pin)
	if err != nil {
		return err
	}
	if s.State == "FENCED" {
		return nil
	}
	if len(s.Launches) != 1 || s.Launches[0].Identity == nil {
		return ErrHold
	}
	l := s.Launches[0]
	if _, ok := m.Runs[l.ID]; !ok || (l.State != "REGISTERED" && l.State != "FENCED") {
		return ErrHold
	}
	observer, ok := b.(stoppedObserver)
	if !ok {
		return ErrHold
	}
	// Do not revoke a live worker merely because maintenance inspected it.
	if err := observer.VerifyStopped(ctx, l.ID, *l.Identity); err != nil {
		return ErrHold
	}
	return lock(ctx, m.Pin, func() error { return c.RecoverFence(ctx, m.Pin, b) })
}

// RunReadonlyMaintenance belongs to the broker service, independent of MCP/AI.
// Every sweep is bounded; shutdown drains the current non-signalling sweep.
func RunReadonlyMaintenance(ctx context.Context, report func(error)) {
	runReadonlyMaintenance(ctx, 30*time.Second, MaintainReadonlyWorkers, report)
}

func runReadonlyMaintenance(ctx context.Context, interval time.Duration, maintain func(context.Context, string) (string, error), report func(error)) {
	cursor := ""
	lastError := ""
	nextReport := time.Time{}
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
		sweep, cancel := context.WithTimeout(ctx, 10*time.Second)
		next, err := maintain(sweep, cursor)
		cancel()
		cursor = next
		if err != nil && report != nil && ctx.Err() == nil && (err.Error() != lastError || !time.Now().Before(nextReport)) {
			report(err)
			lastError = err.Error()
			nextReport = time.Now().Add(5 * time.Minute)
		} else if err == nil {
			lastError = ""
		}
		timer.Reset(interval)
	}
}
