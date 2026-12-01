// Package train schedules and journals the full releases of the card lane.
package train

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"mcpshka/internal/cardlane"
	"mcpshka/internal/statestore"
	"mcpshka/internal/versionbump"
)

const Threshold = 10
const prefix = "versions/trains/"
const active = prefix + "active"

type Card struct {
	ID, Version, Commit, Base, Code string
}

type Event struct {
	At     time.Time `json:"at"`
	Step   string    `json:"step"`
	Detail string    `json:"detail"`
}

type Run struct {
	Branch         string            `json:"branch,omitempty"`
	Tip            string            `json:"tip,omitempty"`
	Suspects       []Card            `json:"suspects,omitempty"`
	Culprit        Card              `json:"culprit,omitempty"`
	RecoveryCommit string            `json:"recovery_commit,omitempty"`
	ID             string            `json:"id"`
	Owner          string            `json:"owner"`
	Base           string            `json:"base"`
	Version        string            `json:"version,omitempty"`
	Commit         string            `json:"commit,omitempty"`
	Reason         string            `json:"reason"`
	Stage          string            `json:"stage"`
	Events         []Event           `json:"events"`
	Cards          []Card            `json:"cards,omitempty"`
	Excluded       map[string]string `json:"excluded,omitempty"`
	Packages       []string          `json:"packages,omitempty"`
	Search         Search            `json:"search"`
	ProbeJob       string            `json:"probe_job,omitempty"`
	Recovery       string            `json:"recovery,omitempty"`
	Evidence       string            `json:"evidence,omitempty"`
}

func (r *Run) Move(now time.Time, step, detail string) {
	r.Stage = step
	r.Events = append(r.Events, Event{now.UTC().Truncate(time.Second), step, detail})
}
func (r Run) Done() bool { return r.Stage == "GREEN" || r.Stage == "RED" }

type Status struct {
	Last   string    `json:"last_train"`
	LastAt time.Time `json:"last_train_at"`
	Cards  int       `json:"cards_since"`
	Next   time.Time `json:"next_run"`
	Reason string    `json:"reason"`
	Run    *Run      `json:"run,omitempty"`
}

func Schedule(now, lastAttempt time.Time, cards int, newCards bool) (time.Time, string) {
	now = now.In(time.FixedZone("MSK", 3*60*60))
	night := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, now.Location())
	if now.Before(night) {
		night = night.AddDate(0, 0, -1)
	}
	if cards >= Threshold && newCards {
		return now, "ten_cards"
	}
	// 01.12: a nightly train with no card pinned 0.21.0 identical to the
	// installed release and held a full run; nothing to integrate, no train.
	if cards == 0 {
		return night.AddDate(0, 0, 1), "no_cards"
	}
	if lastAttempt.Before(night) {
		return now, "nightly"
	}
	return night.AddDate(0, 0, 1), "waiting"
}

type Journal struct{ DB *statestore.DB }

func (j Journal) Current(ctx context.Context) (Run, []byte, error) {
	var r Run
	if j.DB == nil {
		return r, nil, errors.New("version journal unavailable")
	}
	raw, err := j.DB.GetContext(ctx, active)
	if errors.Is(err, os.ErrNotExist) {
		return r, nil, nil
	}
	if err != nil {
		return r, nil, err
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return r, nil, err
	}
	if r.ID == "" || len(r.Events) == 0 {
		return r, nil, errors.New("invalid active train journal")
	}
	return r, raw, nil
}

func runID(owner, key string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(owner+"\x00"+key)))[:32]
}

func (j Journal) Find(ctx context.Context, owner, key string) (Run, error) {
	r, _, err := j.Current(ctx)
	id := runID(owner, key)
	if err != nil || r.ID == id {
		return r, err
	}
	raw, err := j.DB.GetContext(ctx, prefix+id)
	r = Run{}
	if errors.Is(err, os.ErrNotExist) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(raw, &r)
}

func (j Journal) Start(ctx context.Context, now time.Time, base, owner, key, reason string, cards []Card, excluded map[string]string) (Run, error) {
	var r Run
	id := runID(owner, key)
	if j.DB == nil {
		return r, errors.New("version journal unavailable")
	}
	current, before, err := j.Current(ctx)
	if err != nil {
		return r, err
	}
	if current.ID == id {
		return current, nil
	}
	old, err := j.DB.GetContext(ctx, prefix+id)
	if err == nil {
		return r, json.Unmarshal(old, &r)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	if current.ID != "" && !current.Done() {
		return current, errors.New("a train is already running")
	}
	r = Run{ID: id, Base: base, Owner: owner, Reason: reason, Cards: cards, Excluded: excluded}
	r.Move(now, "QUEUED", reason)
	raw, _ := json.Marshal(r)
	var ok bool
	if before == nil {
		ok, err = j.DB.PutIfAbsent(active, raw)
	} else {
		ok, err = j.DB.Replace(active, before, raw)
	}
	if err == nil && !ok {
		err = errors.New("train changed concurrently; retry request")
	}
	return r, err
}

func (j Journal) Save(r Run, before []byte) error {
	raw, _ := json.Marshal(r)
	var ok bool
	var err error
	if r.Done() {
		ok, err = j.DB.ReplaceWithJournal(active, before, raw, prefix+r.ID, raw)
	} else {
		ok, err = j.DB.Replace(active, before, raw)
	}
	if err == nil && !ok {
		return errors.New("train changed concurrently")
	}
	return err
}

func (j Journal) Releases(ctx context.Context, installed string) (Status, []Card, error) {
	v, err := versionbump.Parse(installed)
	if err != nil {
		return Status{}, nil, err
	}
	if j.DB == nil {
		return Status{}, nil, errors.New("version journal unavailable")
	}
	status := Status{Last: v.Train().String()}
	latest := map[string]Card{}
	err = j.DB.ScanContext(ctx, "versions/"+strings.TrimSuffix(status.Last, "0"), func(key string, raw []byte) error {
		version := strings.TrimPrefix(key, "versions/")
		parsed, err := versionbump.Parse(version)
		if err != nil || parsed.Patch > v.Patch {
			return nil
		}
		var record cardlane.VersionRecord
		if err := json.Unmarshal(raw, &record); err != nil {
			return err
		}
		if record.BaseTrain != status.Last {
			return nil
		}
		if record.Kind == "train" {
			status.LastAt = record.InstalledAt
		}
		if record.Kind == "card" {
			last, _ := versionbump.Parse(latest[record.Card].Version)
			if record.Card != "" && parsed.Patch >= last.Patch {
				latest[record.Card] = Card{ID: record.Card, Version: version, Commit: record.Commit}
			}
		}
		return nil
	})
	cards := make([]Card, 0, len(latest))
	for _, c := range latest {
		cards = append(cards, c)
	}
	slices.SortFunc(cards, func(a, b Card) int {
		av, _ := versionbump.Parse(a.Version)
		bv, _ := versionbump.Parse(b.Version)
		return av.Patch - bv.Patch
	})
	return status, cards, err
}

func (r Run) Excludes(c Card) bool {
	version, ok := r.Excluded[c.ID]
	return ok && version == c.Version
}

func (j Journal) Status(ctx context.Context, now time.Time, installed string) (Status, []Card, error) {
	status, cards, err := j.Releases(ctx, installed)
	if err != nil {
		return status, nil, err
	}
	r, _, err := j.Current(ctx)
	if err != nil {
		return status, nil, err
	}
	attempt := status.LastAt
	fresh := true
	if r.ID != "" {
		status.Run = &r
		if r.Events[0].At.After(attempt) {
			attempt = r.Events[0].At
		}
		if r.Base == status.Last {
			fresh = false
			included := map[string]string{}
			for _, c := range r.Cards {
				included[c.ID] = c.Commit
			}
			for _, c := range cards {
				if included[c.ID] != c.Commit && !r.Excludes(c) {
					fresh = true
				}
			}
		}
		kept := cards[:0]
		for _, c := range cards {
			if r.Base != status.Last || !r.Excludes(c) {
				kept = append(kept, c)
			}
		}
		cards = kept
	}
	status.Cards = len(cards)
	status.Next, status.Reason = Schedule(now, attempt, status.Cards, fresh)
	if status.Run != nil && !status.Run.Done() {
		status.Reason = status.Run.Stage
	}
	return status, cards, nil
}

func Describe(db *statestore.DB, installed string) func(context.Context) string {
	return func(ctx context.Context) string {
		ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
		defer cancel()
		status, _, err := (Journal{db}).Status(ctx, time.Now(), installed)
		if err != nil {
			return ""
		}
		return fmt.Sprintf("поезд: %d карточек с %s, следующий ~%s", status.Cards, status.Last, status.Next.Format("02.01 15:04"))
	}
}
