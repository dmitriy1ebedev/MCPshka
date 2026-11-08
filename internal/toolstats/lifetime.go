package toolstats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Lifetime totals survive restarts (MCP-151): a window since the last start
// cannot tell a dead tool from a quiet day; the ledger can. Still no
// arguments or results — names, counts and the last use only.
type lifetime struct {
	Calls  int       `json:"calls"`
	Errors int       `json:"errors"`
	Last   time.Time `json:"last,omitempty"`
}

type ledger struct {
	Since time.Time            `json:"since"`
	Tools map[string]*lifetime `json:"tools"`
}

// Persist loads the ledger at path (or starts one) and saves it every
// interval; the returned stop saves once more. A damaged file starts a new
// ledger instead of blocking the server.
func (s *Stats) Persist(path string, every time.Duration) (stop func()) {
	s.mu.Lock()
	s.path = path
	s.ledger = ledger{Since: s.started, Tools: map[string]*lifetime{}}
	if raw, err := os.ReadFile(path); err == nil {
		var l ledger
		if json.Unmarshal(raw, &l) == nil && !l.Since.IsZero() && l.Tools != nil {
			s.ledger = l
		}
	}
	s.mu.Unlock()
	done := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				_ = s.save()
			case <-done:
				return
			}
		}
	}()
	return func() {
		close(done)
		<-finished
		_ = s.save()
	}
}

func (s *Stats) save() error {
	s.mu.Lock()
	if s.path == "" || !s.dirty {
		s.mu.Unlock()
		return nil
	}
	raw, err := json.Marshal(s.ledger)
	path := s.path
	s.dirty = false
	s.mu.Unlock()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tool-usage-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err = tmp.Write(raw); err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// recordLifetime is called with s.mu held.
func (s *Stats) recordLifetime(tool string, end time.Time, failed bool) {
	if s.ledger.Tools == nil {
		return
	}
	l := s.ledger.Tools[tool]
	if l == nil {
		l = &lifetime{}
		s.ledger.Tools[tool] = l
	}
	l.Calls++
	if failed {
		l.Errors++
	}
	if end.After(l.Last) {
		l.Last = end
	}
	s.dirty = true
}

// LedgerSince is when lifetime counting began (zero: not persisted).
func (s *Stats) LedgerSince() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ledger.Tools == nil {
		return time.Time{}
	}
	return s.ledger.Since
}
