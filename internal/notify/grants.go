package notify

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"mcpshka/internal/statestore"
)

const grantPrefix = "notify/grants/"

// GrantWarn is how long before the end of a Face ID window the owner is told.
const GrantWarn = 2 * time.Hour

// rememberGrant keeps an approved challenge so its window can be watched.
func rememberGrant(db *statestore.DB, c AdminChallenge) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return db.Put(grantPrefix+c.ID+".json", raw)
}

// ObserveCurrentGrant follows the broker's current grant, including windows
// renewed directly from the owner portal.
func ObserveCurrentGrant(ctx context.Context, db *statestore.DB, id, owner, state string, expires *time.Time, now time.Time) error {
	if expires != nil && id != "" && owner != "" {
		if err := rememberGrant(db, AdminChallenge{ID: id, Owner: owner, ExpiresAt: *expires}); err != nil {
			return err
		}
	}
	return ObserveGrants(ctx, db, func(_ context.Context, c AdminChallenge) (string, *time.Time, error) {
		if c.ID == id && c.Owner == owner {
			return state, expires, nil
		}
		return "superseded", nil, nil
	}, now)
}

// GrantProbe reads a session's state and grant end (nil when unknown).
type GrantProbe func(context.Context, AdminChallenge) (string, *time.Time, error)

// ObserveGrants turns the end of a Face ID window into owner events: a warning
// GrantWarn before it ends and a BLOCKED event once it has ended, so the
// window never lapses silently (27.11: expired at 11:14, nobody knew).
func ObserveGrants(ctx context.Context, db *statestore.DB, probe GrantProbe, now time.Time) error {
	if db == nil {
		return errors.New("NOTIFY_STATE_UNAVAILABLE")
	}
	if probe == nil {
		return nil
	}
	type grant struct {
		c   AdminChallenge
		raw []byte
	}
	var all []grant
	if err := db.ScanContext(ctx, grantPrefix, func(_ string, raw []byte) error {
		var c AdminChallenge
		if json.Unmarshal(raw, &c) != nil || c.ID == "" {
			return errors.New("NOTIFY_CORRUPTED")
		}
		if len(all) >= 64 {
			return errors.New("NOTIFY_GRANT_BUDGET")
		}
		all = append(all, grant{c, append([]byte{}, raw...)})
		return nil
	}); err != nil {
		return err
	}
	for _, g := range all {
		state, end, err := probe(ctx, g.c)
		if err != nil {
			continue // unknown is not "fine" and not "expired": look again next tick
		}
		var expires time.Time
		if end != nil {
			expires = *end
		}
		key := "face-id-window/" + g.c.Owner + "/" + g.c.ID
		ref := &Reference{Kind: "face-id-renewal", ID: g.c.ID}
		soon := Event{Key: key + "/soon", Severity: "WARNING", Source: "face_id", NextSafeAction: "admin_session_prepare", Ref: ref}
		ended := Event{Key: key + "/ended", Severity: "BLOCKED", Source: "face_id", NextSafeAction: "admin_session_prepare", Ref: ref}
		switch {
		case state == "active" && !expires.IsZero() && now.Before(expires.Add(-GrantWarn)):
			_ = Record(db, soon, true, now)
			_ = Record(db, ended, true, now)
		case state == "active" && !expires.IsZero() && now.Before(expires):
			soon.Message = "Окно Face ID закончится в " + msk(expires) + " — продлите по ссылке или напишите в чат «продли Face ID»"
			soon.SourceObservedAt = &now
			_ = Record(db, soon, false, now)
		case !expires.IsZero() && (state == "expired" || state == "active" && !now.Before(expires)):
			_ = Record(db, soon, true, now)
			ended.Message = "Окно Face ID закончилось в " + msk(expires) + ". Продлите его по ссылке или напишите в чат «продли Face ID»"
			ended.SourceObservedAt = &now
			_ = Record(db, ended, false, now)
		default: // closed, revoked, replaced: a newer window takes over
			_ = Record(db, soon, true, now)
			_ = Record(db, ended, true, now)
			_, _ = db.Delete(grantPrefix+g.c.ID+".json", g.raw)
		}
	}
	return nil
}

func msk(t time.Time) string {
	return t.In(time.FixedZone("MSK", 3*3600)).Format("15:04")
}
