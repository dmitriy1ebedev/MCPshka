package cardlane

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"mcpshka/internal/cardflag"
	"mcpshka/internal/memory"
	"mcpshka/internal/notify"
	"mcpshka/internal/statestore"
	"mcpshka/internal/versionbump"
)

const observationKey = "card-observation/active"
const observeFor = 20 * time.Minute
const observationDeadline = 30 * time.Minute

type Card struct {
	Version string `json:"version"`
	ID      string `json:"card"`
	Commit  string `json:"commit"`
	Owner   string `json:"owner"`
	Gated   bool   `json:"gated"`
}

type observation struct {
	Card
	Before      Sample
	InstalledAt time.Time
	RollbackAt  time.Time
	Reason      string
	Result      string
	Notified    bool
}

type Observer struct {
	DB        *statestore.DB
	Flags     *cardflag.Store
	Memory    memory.Opener
	Now       func() time.Time
	Installed func(context.Context) string
	Sample    func(context.Context, Card, time.Time) (Sample, error)
	// Rollback starts the paired rollback under the installing owner's live
	// administrative session. The watcher independently verifies the outcome.
	Rollback         func(context.Context, Card) error
	RollbackVerified func(context.Context, Card, string) bool
}

// Prepare records the baseline before starting an install. B must cancel a
// failed install or call MarkInstalled after exact successful install verification.
func (o *Observer) Prepare(ctx context.Context, card Card) error {
	now := o.Now().UTC()
	record, err := releaseRecord(card.Version, card.ID, card.Commit, now)
	if err != nil {
		return err
	}
	if err := checkJournalEntry(ctx, o.DB, card.Version, record); err != nil {
		return err
	}
	if !cardflag.Valid(card.ID) || card.Owner == "" {
		return errors.New("card and installing owner required")
	}
	if err := o.checkPredecessor(ctx, card.Version); err != nil {
		return err
	}
	previous, raw, err := o.read(ctx)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if raw != nil && !previous.Notified {
		if previous.Card == card && previous.InstalledAt.IsZero() {
			return nil
		}
		return fmt.Errorf("card %s still has an active install or observation", previous.ID)
	}
	sample, err := o.Sample(ctx, card, now.Add(-observeFor))
	if err != nil {
		return err
	}
	return o.save(raw, observation{Card: card, Before: sample})
}

// Cancel allows B to clear a prepared baseline after confirmed install failure.
func (o *Observer) Cancel(ctx context.Context, card Card) error {
	item, raw, err := o.read(ctx)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if item.Card != card || !item.InstalledAt.IsZero() || o.Installed(ctx) == card.Version {
		return errors.New("cannot cancel observation of an installed or different card")
	}
	deleted, err := o.DB.Delete(observationKey, raw)
	if err == nil && !deleted {
		return errors.New("card observation changed concurrently")
	}
	return err
}

// MarkInstalled journals the release and enables a new flag. It can be
// retried after a restart without overriding the operator's flag.
func (o *Observer) MarkInstalled(ctx context.Context, card Card) error {
	item, raw, err := o.read(ctx)
	if err != nil {
		return err
	}
	if item.Card != card {
		return errors.New("card differs from prepared observation")
	}
	if !item.InstalledAt.IsZero() {
		return nil
	}
	if o.Installed(ctx) != card.Version {
		return errors.New("installed version differs from prepared card")
	}
	now := o.Now().UTC()
	if err := RecordInstalled(o.DB, card.Version, card.ID, card.Commit, now); err != nil {
		return err
	}
	if _, err := o.Flags.Activate(card.ID, card.Version, now); err != nil {
		return err
	}
	item.InstalledAt = now
	return o.save(raw, item)
}

func (o *Observer) checkPredecessor(ctx context.Context, version string) error {
	v, _ := versionbump.Parse(version)
	previous, ok := v.PreviousCard()
	if !ok || o.Installed(ctx) != previous.String() {
		return errors.New("card must follow its installed immediate predecessor")
	}
	return nil
}

func (o *Observer) Tick(ctx context.Context) error {
	item, raw, err := o.read(ctx)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || item.Notified || item.InstalledAt.IsZero() {
		return err
	}
	now := o.Now().UTC()
	if item.Result != "" {
		if err := o.announce(ctx, item, now); err != nil {
			return err
		}
		item.Notified = true
		return o.save(raw, item)
	}

	current := o.Installed(ctx)
	if !item.RollbackAt.IsZero() {
		v, _ := versionbump.Parse(item.Version)
		previous, _ := v.PreviousCard()
		switch {
		case current == previous.String() && o.RollbackVerified(ctx, item.Card, current):
			item.Result = "восстановлена версия " + current
		case now.Sub(item.RollbackAt) >= 5*time.Minute:
			item.Result = "откат не подтверждён"
		default:
			return nil
		}
		return o.save(raw, item)
	}
	elapsed := now.Sub(item.InstalledAt)
	if elapsed < observeFor {
		return nil
	}
	if current != item.Version {
		if current == "" && elapsed < observationDeadline {
			return nil
		}
		item.Result = "наблюдение прервано: версия карточки не подтверждена"
		return o.save(raw, item)
	}
	after, err := o.Sample(ctx, item.Card, item.InstalledAt)
	if err != nil {
		if elapsed < observationDeadline {
			return err
		}
		item.Result = "наблюдение не завершено: host_triage недоступен"
		return o.save(raw, item)
	}
	reason := degradation(item.Before, after)
	if reason == "" {
		item.Result = "наблюдение завершено без выявленной деградации"
		return o.save(raw, item)
	}
	item.Reason = reason
	if item.Gated {
		if _, err := o.Flags.Set(item.ID, "off", "cardlane", reason, now); err != nil {
			return err
		}
		item.Result = "флаг выключен"
		return o.save(raw, item)
	}
	// Save intent first. After controller restart or a lost dispatch reply, only
	// verify the running pair. A replay could affect a later installation.
	item.RollbackAt = now
	if err := o.save(raw, item); err != nil {
		return err
	}
	return o.Rollback(ctx, item.Card)
}

func (o *Observer) read(ctx context.Context) (observation, []byte, error) {
	var item observation
	if o.DB == nil {
		return item, nil, errors.New("card observation state unavailable")
	}
	raw, err := o.DB.GetContext(ctx, observationKey)
	if err == nil {
		err = json.Unmarshal(raw, &item)
	}
	return item, raw, err
}

func (o *Observer) save(before []byte, item observation) error {
	after, _ := json.Marshal(item)
	var ok bool
	var err error
	if before == nil {
		ok, err = o.DB.PutIfAbsent(observationKey, after)
	} else {
		ok, err = o.DB.Replace(observationKey, before, after)
	}
	if err == nil && !ok {
		return errors.New("card observation changed concurrently")
	}
	return err
}

func (o *Observer) announce(ctx context.Context, item observation, now time.Time) error {
	title := item.ID + " · " + item.Version
	msg := title + " · " + item.Result
	if item.Reason != "" {
		msg += " · " + item.Reason
	}
	severity := "INFO"
	if item.Reason != "" || item.Result != "наблюдение завершено без выявленной деградации" {
		severity = "WARNING"
	}
	if err := notify.Record(o.DB, notify.Event{Key: "cardlane/" + item.Version, Severity: severity, Message: msg, Source: "cardlane"}, false, now); err != nil || severity == "INFO" {
		return err
	}
	mem, err := o.Memory()
	if err != nil {
		return err
	}
	_, _, err = mem.Write(ctx, memory.Record{Kind: "problem", Title: title, Body: msg, Project: "mcpshka", Source: "cardlane/" + item.Version})
	return err
}
