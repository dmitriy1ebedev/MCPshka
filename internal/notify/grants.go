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
		soon := Event{Key: "face-id-window/" + g.c.Owner + "/soon", Severity: "WARNING", Source: "face_id", NextSafeAction: "admin_session_prepare"}
		ended := Event{Key: "face-id-window/" + g.c.Owner + "/ended", Severity: "BLOCKED", Source: "face_id", NextSafeAction: "admin_session_prepare"}
		switch {
		case state == "active" && !expires.IsZero() && now.Before(expires.Add(-GrantWarn)):
			_ = Record(db, soon, true, now)
			_ = Record(db, ended, true, now)
		case state == "active" && !expires.IsZero() && now.Before(expires):
			soon.Message = "Окно Face ID закончится в " + msk(expires) + " — продлите: напишите в чат «продли Face ID»"
			soon.SourceObservedAt = &now
			_ = Record(db, soon, false, now)
		case state == "expired" || state == "active" && !expires.IsZero() && !now.Before(expires):
			_ = Record(db, soon, true, now)
			end := expires
			if end.IsZero() {
				end = now
			}
			ended.Message = "Окно Face ID закончилось в " + msk(end) + " — чаты не могут подтверждать действия. Напишите в чат «продли Face ID»"
			ended.SourceObservedAt = &now
			_ = Record(db, ended, false, now)
			if now.Sub(end) > 24*time.Hour {
				_, _ = db.Delete(grantPrefix+g.c.ID+".json", g.raw)
			}
		default: // closed, revoked, replaced: a newer window takes over
			_, _ = db.Delete(grantPrefix+g.c.ID+".json", g.raw)
		}
	}
	return nil
}

func msk(t time.Time) string {
	return t.In(time.FixedZone("MSK", 3*3600)).Format("15:04")
}
