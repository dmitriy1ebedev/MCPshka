// Package cardflag stores runtime switches and their audit history.
package cardflag

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"mcpshka/internal/statestore"
)

const prefix = "card-flags/"
const ttl = 5 * time.Second

var cardID = regexp.MustCompile(`^MCP-[0-9]{3,10}$`)

func Valid(card string) bool { return cardID.MatchString(card) }

type Change struct {
	State  string    `json:"state"`
	Actor  string    `json:"actor"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

type Flag struct {
	Card string `json:"card"`
	Change
	History []Change `json:"history"`
}

type cacheEntry struct {
	on      bool
	expires time.Time
}

type Store struct {
	db    *statestore.DB
	mu    sync.Mutex
	cache map[string]cacheEntry
}

func New(db *statestore.DB) *Store { return &Store{db: db, cache: make(map[string]cacheEntry)} }

type contextKey struct{}

func WithStore(ctx context.Context, s *Store) context.Context {
	return context.WithValue(ctx, contextKey{}, s)
}

func On(ctx context.Context, card string) bool {
	s, _ := ctx.Value(contextKey{}).(*Store)
	return s != nil && s.On(ctx, card)
}

func (s *Store) On(ctx context.Context, card string) bool {
	if s.db == nil || !Valid(card) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if entry, ok := s.cache[card]; ok && now.Before(entry.expires) {
		return entry.on
	}
	raw, err := s.db.GetContext(ctx, prefix+card)
	var flag Flag
	on := err == nil && json.Unmarshal(raw, &flag) == nil && flag.State == "on"
	if err == nil || errors.Is(err, os.ErrNotExist) {
		s.cache[card] = cacheEntry{on, now.Add(ttl)}
	}
	return on
}

func (s *Store) Activate(card, version string, now time.Time) (Flag, error) {
	return s.change(card, "on", "cardlane", "installed "+version, now, true)
}

func (s *Store) Set(card, state, actor, reason string, now time.Time) (Flag, error) {
	return s.change(card, state, actor, reason, now, false)
}

func (s *Store) change(card, state, actor, reason string, now time.Time, initial bool) (Flag, error) {
	reason = strings.TrimSpace(reason)
	if !Valid(card) || state != "on" && state != "off" || actor == "" || reason == "" || len(reason) > 1024 {
		return Flag{}, errors.New("expected MCP-NNN, on/off, actor and a reason of at most 1024 bytes")
	}
	if s.db == nil {
		return Flag{}, errors.New("card flag state unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := prefix + card
	for range 8 {
		before, err := s.db.Get(key)
		flag := Flag{Card: card}
		switch {
		case err == nil:
			if err := json.Unmarshal(before, &flag); err != nil {
				return Flag{}, err
			}
			if initial || flag.State == state && flag.Actor == actor && flag.Reason == reason {
				return flag, nil
			}
		case errors.Is(err, os.ErrNotExist):
		default:
			return Flag{}, err
		}
		flag.Change = Change{state, actor, reason, now.UTC()}
		flag.History = append(flag.History, flag.Change)
		after, _ := json.Marshal(flag)
		var ok bool
		if before == nil {
			ok, err = s.db.PutIfAbsent(key, after)
		} else {
			ok, err = s.db.Replace(key, before, after)
		}
		if err != nil {
			return Flag{}, err
		}
		if ok {
			delete(s.cache, card)
			return flag, nil
		}
	}
	return Flag{}, errors.New("card flag changed concurrently")
}

func (s *Store) List(ctx context.Context) ([]Flag, error) {
	flags := []Flag{}
	if s.db == nil {
		return flags, errors.New("card flag state unavailable")
	}
	err := s.db.ScanContext(ctx, prefix, func(_ string, raw []byte) error {
		var flag Flag
		if err := json.Unmarshal(raw, &flag); err != nil {
			return err
		}
		flags = append(flags, flag)
		return nil
	})
	return flags, err
}
