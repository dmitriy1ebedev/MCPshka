package runnerhub

import (
	"errors"
	"os"
	"strings"
	"time"
)

// Live reports whether the runner has checked in recently and is enabled.
func (r Runner) Live(now time.Time) bool {
	return !r.Disabled && now.Sub(r.LastSeen) <= 2*time.Minute
}

func (r Runner) gigaIDE() bool {
	// Workspace autostart registers with a normal owner token and uses its hostname.
	return r.Site == "gigaide" || r.Site == "" && strings.HasPrefix(r.Name, "gigaide-")
}

var errNoGigaPush = errors.New("GigaIDE push is not due")

// ReserveGigaIDEOpen records the cooldown before delivery to prevent duplicate sends.
func (h *Hub) ReserveGigaIDEOpen(id string) (int, error) {
	queued := 0
	err := h.update(func(s *state) error {
		now := h.Now()
		j := find(s, id)
		if j == nil || j.State != Queued || now.Sub(s.GigaOpenPushAt) < 30*time.Minute {
			return errNoGigaPush
		}
		for _, r := range s.Runners {
			if r.Live(now) && (r.gigaIDE() || NeedsMet(j.Needs, r.Caps)) {
				return errNoGigaPush
			}
		}
		for _, j := range s.Jobs {
			if j.State == Queued {
				queued++
			}
		}
		s.GigaOpenPushAt = now
		return nil
	})
	if errors.Is(err, errNoGigaPush) {
		return 0, nil
	}
	return queued, err
}

// ReserveGigaIDEIdle marks the current idle period once for all live GigaIDE runners.
func (h *Hub) ReserveGigaIDEIdle() (bool, error) {
	if _, err := os.Stat(h.path()); err != nil {
		return false, nil
	}
	send := false
	err := h.update(func(s *state) error {
		for _, j := range s.Jobs {
			if j.State == Queued {
				return errNoGigaPush
			}
		}
		var idle []*Runner
		now := h.Now()
		for i := range s.Runners {
			r := &s.Runners[i]
			if !r.Live(now) || !r.gigaIDE() {
				continue
			}
			since := r.IdleSince
			if since.IsZero() {
				since = r.Created
				for _, j := range s.Jobs {
					if j.Runner == r.ID && j.Finished.After(since) {
						since = j.Finished
					}
				}
			}
			if r.Job != "" || now.Sub(since) < 10*time.Minute {
				return errNoGigaPush
			}
			idle = append(idle, r)
			send = send || !r.IdlePushSent
		}
		if !send {
			return errNoGigaPush
		}
		for _, r := range idle {
			r.IdlePushSent = true
		}
		return nil
	})
	if errors.Is(err, errNoGigaPush) {
		return false, nil
	}
	return send, err
}
