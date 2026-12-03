package jobs

import (
	"context"
	"errors"
	"time"
)

// RunCode keeps a quick result in memory. A slow run moves behind a native
// job receipt without re-running the script or extending its own deadline.
func (m *Manager) RunCode(parent context.Context, seconds int, inline time.Duration, run func(context.Context) (any, error)) (any, Snapshot, error) {
	if m == nil {
		return nil, Snapshot{}, errors.New("code_run job manager unavailable")
	}
	m.mu.Lock()
	if m.closing || m.codeRunning >= 2 {
		m.mu.Unlock()
		return nil, Snapshot{}, errors.New("BUSY: code_run execution slots unavailable")
	}
	m.codeRunning++
	m.mu.Unlock()
	release := func() {
		m.mu.Lock()
		m.codeRunning--
		m.mu.Unlock()
	}
	if inline <= 0 {
		job, err := m.startNativeJob(parent, "mcpshka-code", seconds, func(ctx context.Context) (any, error) {
			defer release()
			return run(ctx)
		})
		if err != nil {
			release()
		}
		return nil, job, err
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), time.Duration(seconds)*time.Second)
	type completion struct {
		value any
		err   error
	}
	done := make(chan completion, 1)
	go func() {
		defer cancel()
		value, err := runNative(ctx, run)
		release()
		done <- completion{value, err}
	}()

	timer := time.NewTimer(inline)
	defer timer.Stop()
	select {
	case result := <-done:
		return result.value, Snapshot{}, result.err
	case <-parent.Done():
		cancel()
		return nil, Snapshot{}, parent.Err()
	case <-timer.C:
	}
	job, err := m.startNativeJob(parent, "mcpshka-code", seconds, func(jobCtx context.Context) (any, error) {
		select {
		case result := <-done:
			return result.value, result.err
		case <-jobCtx.Done():
			cancel()
			return nil, jobCtx.Err()
		}
	})
	if err != nil {
		cancel()
	}
	return nil, job, err
}
