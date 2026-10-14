package deploy

import (
	"encoding/json"
	"errors"
	"path/filepath"

	"mcpshka/internal/statestore"
)

// Failure to enumerate/decode authority is a blocker, never evidence of idleness.
func (s *Service) Pending() (bool, error) {
	db, err := statestore.Active(filepath.Dir(s.stateDir))
	if err != nil {
		return false, err
	}
	if db == nil {
		return false, errors.New("deployment verification requires SQLite authority: HOLD")
	}
	keys, err := db.List("deploys/")
	if err != nil {
		return false, err
	}
	if len(keys) > 128 {
		return false, errors.New("deployment verification budget exceeded: HOLD")
	}
	for _, key := range keys {
		raw, err := db.Get(key)
		if err != nil {
			return false, err
		}
		var state Status
		if err := json.Unmarshal(raw, &state); err != nil {
			return false, err
		}
		switch state.State {
		case "succeeded", "failed", "rolled_back":
		default:
			return true, nil
		}
	}
	return false, nil
}
