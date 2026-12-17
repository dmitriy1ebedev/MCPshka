// Package approvallink maps the short links handed to the owner
// (/approval/<8 hex>) to one pending Face ID approval. It reveals only the
// ID; Face ID is still required to finish the approval.
package approvallink

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"time"
)

// ShortLen is the ID prefix used in links: phone terminals wrap the full
// 32-character link and open only its first line.
const ShortLen = 8

// Pending is one resolvable approval. Replaced: the link itself had no
// pending approval, and this is the owner's latest one instead (MCP-342).
type Pending struct {
	ID, Scope string
	Replaced  bool
}

// Store describes where pending sessions live and which are eligible.
type Store struct {
	Dir string
	// PlanTTL bounds how old a prepared plan may be; ChallengeTTL dates
	// sessions written before CreatedAt existed.
	PlanTTL, ChallengeTTL time.Duration
	Scopes                map[string]bool
	Read                  func(path string) ([]byte, error)
}

type session struct {
	ID        string    `json:"id"`
	Scope     string    `json:"scope"`
	Cancelled bool      `json:"cancelled,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at,omitzero"`
}

// Resolve maps a prefix, or "latest" for the bookmarked /approval/ page, to
// the one pending approval younger than PlanTTL.
func (s Store) Resolve(prefix string, now time.Time) (Pending, error) {
	if prefix == "latest" {
		prefix = ""
	} else if len(prefix) < ShortLen || len(prefix) > 31 || !hex(prefix, len(prefix)) {
		return Pending{}, errors.New("invalid approval link")
	}
	names, err := filepath.Glob(filepath.Join(s.Dir, "passkey-"+prefix+"*.json"))
	if err != nil {
		return Pending{}, err
	}
	var best session
	var bestAt time.Time
	found, expired, cancelled := 0, 0, 0
	for _, name := range names {
		raw, err := s.Read(name)
		if err != nil {
			continue
		}
		var p session
		if json.Unmarshal(raw, &p) != nil || !hex(p.ID, 32) || filepath.Base(name) != "passkey-"+p.ID+".json" || !s.Scopes[p.Scope] {
			continue
		}
		if p.Cancelled {
			cancelled++
			continue
		}
		created := p.CreatedAt
		if created.IsZero() {
			created = p.ExpiresAt.Add(-s.ChallengeTTL)
		}
		if now.Sub(created) > s.PlanTTL {
			expired++
			continue
		}
		found++
		if created.After(bestAt) {
			best, bestAt = p, created
		}
	}
	if found == 0 && prefix != "" {
		// A stale link in an in-app browser was a dead end (iPad, 06.12):
		// offer the owner's current request; Face ID still decides.
		if latest, err := s.Resolve("latest", now); err == nil {
			latest.Replaced = true
			return latest, nil
		}
		switch {
		case expired > 0:
			return Pending{}, errors.New("эта ссылка истекла, других ожидающих подтверждений нет")
		case cancelled > 0:
			return Pending{}, errors.New("этот запрос отменён, других ожидающих подтверждений нет")
		}
		return Pending{}, errors.New("по ссылке ничего не ждёт: уже подтверждено или ссылка чужая; других ожидающих подтверждений нет")
	}
	if found == 0 {
		return Pending{}, errors.New("ожидающих подтверждений нет")
	}
	if prefix != "" && found > 1 {
		return Pending{}, errors.New("approval link is ambiguous: use the full link")
	}
	return Pending{ID: best.ID, Scope: best.Scope}, nil
}

// Link uses the shortest unambiguous active prefix and fails closed to the
// full ID when the pending session cannot be resolved safely.
func (s Store) Link(origin, id string, now time.Time) string {
	if !hex(id, 32) {
		return ""
	}
	for n := ShortLen; n < len(id); n++ {
		if p, err := s.Resolve(id[:n], now); err == nil && p.ID == id {
			return origin + "/approval/" + id[:n]
		}
	}
	return origin + "/approval/" + id
}

func hex(v string, length int) bool {
	if len(v) != length {
		return false
	}
	for _, c := range v {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
