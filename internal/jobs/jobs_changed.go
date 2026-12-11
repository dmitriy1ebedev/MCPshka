package jobs

import (
	"context"
	"time"
)

const MaxInlineWait = 45 * time.Second

// Changed is closed when the job leaves its current phase: admission for a
// queued heavy job, the end for a running one. It lets job_wait sleep until
// something happens instead of reading the job (a systemd scope query each
// time) every 500 ms (MCP-273). nil means there is no local signal — a
// foreign, external or reloaded job — and the caller polls.
func (m *Manager) Changed(id string) <-chan struct{} {
	if foreignFor(id) != nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	j := m.jobs[id]
	if j == nil || j.External != nil {
		return nil
	}
	if j.queueDone != nil && !doneClosed(j.queueDone) {
		return j.queueDone
	}
	return j.done
}

func (s Snapshot) Active() bool {
	return s.State == Queued || s.State == Running || s.State == Cancelling
}

// WaitFor waits for completion within budget. A timed-out job keeps running.
func (m *Manager) WaitFor(ctx context.Context, id string, budget time.Duration) (Snapshot, error) {
	if err := ctx.Err(); err != nil {
		return Snapshot{}, err
	}
	s, err := m.Get(id)
	if err != nil || budget <= 0 || !s.Active() {
		return s, err
	}
	timer := time.NewTimer(budget)
	defer timer.Stop()
	changed := m.Changed(id)
	interval := func() time.Duration {
		if changed == nil {
			return 500 * time.Millisecond
		}
		return 5 * time.Second
	}
	ticker := time.NewTicker(interval())
	defer ticker.Stop()
	for s.Active() && (s.State != Queued || s.Error == "" || foreignFor(id) == nil) {
		select {
		case <-ctx.Done():
			return Snapshot{}, ctx.Err()
		case <-timer.C:
			return m.Get(id)
		case <-changed:
			next := m.Changed(id)
			if next == changed {
				next = nil
			}
			changed = next
			ticker.Reset(interval())
		case <-ticker.C:
		}
		s, err = m.Get(id)
		if err != nil {
			return s, err
		}
	}
	return s, nil
}
