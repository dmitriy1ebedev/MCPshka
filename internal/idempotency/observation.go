package idempotency

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// UpdateObservation records bounded read-back inputs separately from the result.
// expected is nil when arming the first attempt.
func (s *Store) UpdateObservation(key, operation, fingerprint string, expected, observation json.RawMessage) error {
	final := s.pathForKey(key)
	data, err := s.readData(final)
	if err != nil {
		return err
	}
	entry, err := decodeEntry(data)
	if err != nil {
		return err
	}
	if entry.KeyHash != hashKey(strings.TrimSpace(key)) || entry.Operation != operation || entry.Fingerprint != fingerprint ||
		entry.State != Pending || !bytes.Equal(entry.Observation, expected) || len(observation) > 16384 {
		return ErrConflict
	}
	entry.Observation = observation
	replacement, err := encodeEntry(entry)
	if err != nil {
		return err
	}
	if s.database != nil {
		ok, err := s.database.Replace(s.databaseKey(final), data, replacement)
		if err == nil && !ok {
			return ErrConflict
		}
		return err
	}
	file, err := writeTemp(s.dir, replacement)
	if err != nil {
		return err
	}
	defer os.Remove(file)
	if err := os.Rename(file, final); err != nil {
		return err
	}
	return syncDir(s.dir)
}

// Observation is available only to server-side adapters.
func (s *Store) Observation(key string, status Status) (json.RawMessage, error) {
	entry, err := s.read(s.pathForKey(strings.TrimSpace(key)))
	if err != nil {
		return nil, err
	}
	if entry.KeyHash != hashKey(strings.TrimSpace(key)) || entry.Operation != status.Operation || entry.Fingerprint != status.Fingerprint {
		return nil, ErrConflict
	}
	return entry.Observation, nil
}

type PendingObservation struct {
	Entry    Entry
	path     string
	previous []byte
}

// PendingObservations pages only armed entries and never reads retry keys.
func (s *Store) PendingObservations(ctx context.Context, after string, limit int) ([]PendingObservation, string, error) {
	if s.database == nil {
		return nil, "", nil
	}
	keys, err := s.database.PendingObservationPage(ctx, after, limit)
	if err != nil {
		return nil, after, err
	}
	page := make([]PendingObservation, 0, len(keys))
	for _, key := range keys {
		previous, err := s.database.GetContext(ctx, key)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, after, err
		}
		entry, err := decodeEntry(previous)
		if err != nil {
			return nil, after, err
		}
		if entry.State == Pending && len(entry.Observation) != 0 && filepath.Base(key) == entry.KeyHash+".json" {
			page = append(page, PendingObservation{Entry: entry, path: filepath.Join(s.dir, filepath.Base(key)), previous: previous})
		}
	}
	if len(keys) < limit {
		return page, "", nil
	}
	return page, keys[len(keys)-1], nil
}

func (s *Store) FinishObservation(p PendingObservation, result any, failed bool) error {
	raw, err := json.Marshal(result)
	if err != nil {
		return err
	}
	state, message := Completed, ""
	if failed {
		state, message = Failed, "verified effect absent after one retry"
	}
	return s.finishEntry(p.path, p.previous, p.Entry, state, raw, message)
}
