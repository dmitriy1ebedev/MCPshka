package mission

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"mcpshka/internal/statestore"
)

// StuckAfter: a live mission without a step for this long waits for a chat (R4).
const StuckAfter = time.Hour

// Stuck lists live missions (not DONE, CANCELLED or EXPIRED) whose last
// update is older than after: the chat that drove them is gone, and a new
// chat continues them with mission_status → mission_resume.
func Stuck(db *statestore.DB, now time.Time, after time.Duration) ([]string, error) {
	keys, err := db.List("missions/")
	if err != nil {
		return nil, err
	}
	var out []string
	for i, key := range keys {
		if i == 256 {
			break
		}
		raw, err := db.Get(key)
		if err != nil {
			continue
		}
		var s struct {
			ID        string    `json:"id"`
			State     string    `json:"state"`
			Current   int       `json:"current"`
			Steps     []any     `json:"steps"`
			UpdatedAt time.Time `json:"updated_at"`
		}
		if json.Unmarshal(raw, &s) != nil || s.ID == "" {
			continue
		}
		switch s.State {
		case "DONE", "CANCELLED", "EXPIRED":
			continue
		}
		if !s.UpdatedAt.IsZero() && now.Sub(s.UpdatedAt) >= after {
			out = append(out, fmt.Sprintf("%s %s %d/%d", s.ID, s.State, s.Current, len(s.Steps)))
		}
	}
	sort.Strings(out)
	return out, nil
}

// StuckBrief is one MOTD/hook line, empty when nothing waits.
func StuckBrief(db *statestore.DB, now time.Time) string {
	if db == nil {
		return ""
	}
	ids, err := Stuck(db, now, StuckAfter)
	if err != nil || len(ids) == 0 {
		return ""
	}
	shown := ids
	if len(shown) > 3 {
		shown = append(shown[:3:3], "…")
	}
	return fmt.Sprintf("Миссии ждут чат: %d — %s", len(ids), strings.Join(shown, "; "))
}
