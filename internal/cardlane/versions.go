// Package cardlane contains the release journal and observation hooks shared
// by card shipping, the release watcher and the installed-version displays.
package cardlane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"mcpshka/internal/cardflag"
	"mcpshka/internal/statestore"
	"mcpshka/internal/versionbump"
)

const versionPrefix = "versions/"

var commitID = regexp.MustCompile(`^[a-f0-9]{40}$`)

type VersionRecord struct {
	Kind        string    `json:"kind"`
	Card        string    `json:"card,omitempty"`
	BaseTrain   string    `json:"base_train"`
	Commit      string    `json:"commit"`
	InstalledAt time.Time `json:"installed_at"`
}

func releaseRecord(version, card, commit string, now time.Time) (VersionRecord, error) {
	v, err := versionbump.Parse(version)
	if err != nil {
		return VersionRecord{}, err
	}
	if !commitID.MatchString(commit) || now.IsZero() || v.Patch == 0 && card != "" || v.Patch != 0 && !cardflag.Valid(card) {
		return VersionRecord{}, errors.New("invalid release journal entry")
	}
	kind := "train"
	if v.Patch != 0 {
		kind = "card"
	}
	return VersionRecord{kind, card, v.Train().String(), commit, now.UTC()}, nil
}

// RecordInstalled runs after exact installed-version and commit verification.
// A retry preserves the original timestamp and cannot reassign a version.
func RecordInstalled(db *statestore.DB, version, card, commit string, now time.Time) error {
	rec, err := releaseRecord(version, card, commit, now)
	if err != nil {
		return err
	}
	if db == nil {
		return errors.New("version journal unavailable")
	}
	raw, _ := json.Marshal(rec)
	key := versionPrefix + version
	created, err := db.PutIfAbsent(key, raw)
	if created || err != nil {
		return err
	}
	return checkJournalEntry(context.Background(), db, version, rec)
}

func checkJournalEntry(ctx context.Context, db *statestore.DB, version string, rec VersionRecord) error {
	if db == nil {
		return errors.New("version journal unavailable")
	}
	raw, err := db.GetContext(ctx, versionPrefix+version)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var existing VersionRecord
	if json.Unmarshal(raw, &existing) != nil || existing.Kind != rec.Kind || existing.BaseTrain != rec.BaseTrain || existing.Card != rec.Card || existing.Commit != rec.Commit {
		return fmt.Errorf("version %s already has a different release journal entry", version)
	}
	return nil
}

// RecordRunningTrain journals a direct install after its protected audit confirms success.
func RecordRunningTrain(ctx context.Context, db *statestore.DB, installed string, now time.Time, rootStatus func(context.Context, string) ([]byte, error)) error {
	v, err := versionbump.Parse(installed)
	if db == nil || err != nil || v.Patch != 0 {
		return nil
	}
	if _, err := db.GetContext(ctx, versionPrefix+installed); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	raw, err := rootStatus(ctx, installed)
	if err != nil {
		return err
	}
	var status struct {
		Version string `json:"version"`
		Commit  string `json:"commit"`
		State   string `json:"state"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		return err
	}
	if status.Version != installed || status.State != "SUCCEEDED" {
		return nil
	}
	return RecordInstalled(db, installed, "", status.Commit, now)
}

// Summary falls back to the running version for installations without a journal.
func Summary(ctx context.Context, db *statestore.DB, installed string) string {
	v, err := versionbump.Parse(installed)
	if db == nil || err != nil || v.Patch == 0 {
		return installed
	}
	ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	type item struct {
		patch int
		card  string
	}
	var cards []item
	base := v.Train().String()
	err = db.ScanContext(ctx, versionPrefix+strings.TrimSuffix(base, "0"), func(key string, raw []byte) error {
		candidate, err := versionbump.Parse(strings.TrimPrefix(key, versionPrefix))
		if err != nil || candidate.Patch == 0 || candidate.Patch > v.Patch {
			return nil
		}
		var rec VersionRecord
		if err := json.Unmarshal(raw, &rec); err != nil {
			return err
		}
		if rec.Kind == "card" && rec.BaseTrain == base && cardflag.Valid(rec.Card) {
			cards = append(cards, item{candidate.Patch, rec.Card})
		}
		return nil
	})
	if err != nil || len(cards) != v.Patch {
		return installed
	}
	sort.Slice(cards, func(i, j int) bool { return cards[i].patch < cards[j].patch })
	ids := make([]string, len(cards))
	for i, card := range cards {
		ids[i] = card.card
	}
	noun := "карточек"
	if len(ids)%100 < 11 || len(ids)%100 > 14 {
		switch len(ids) % 10 {
		case 1:
			noun = "карточка"
		case 2, 3, 4:
			noun = "карточки"
		}
	}
	return fmt.Sprintf("%s · поезд %s + %d %s (%s)", installed, base, len(ids), noun, strings.Join(ids, ", "))
}

// Describe binds the running version to a shared display callback.
func Describe(db *statestore.DB, installed string) func(context.Context) string {
	return func(ctx context.Context) string { return Summary(ctx, db, installed) }
}

// PlanCardBump computes the next card version and the three edits to commit together.
func PlanCardBump(root, installed string) (string, []versionbump.Edit, error) {
	current, err := versionbump.Parse(installed)
	if err != nil {
		return "", nil, err
	}
	next, err := current.NextCard()
	if err != nil {
		return "", nil, err
	}
	edits, err := versionbump.Plan(root, current, next)
	if err != nil {
		return "", nil, err
	}
	return next.String(), edits, nil
}
