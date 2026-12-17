package permitrecord

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"mcpshka/internal/statestore"
)

var errHealthScanFull = errors.New("health permit window full")

// PermitHealth is observation only: an overdue permit never authorizes fencing.
type PermitHealth struct {
	State        string    `json:"state"`
	CapturedAt   time.Time `json:"captured_at"`
	Checked      int       `json:"checked"`
	Pending      int       `json:"pending"`
	Overdue      int       `json:"overdue"`
	Unknown      int       `json:"unknown"`
	Truncated    bool      `json:"truncated"`
	LimitSeconds int64     `json:"limit_seconds"`
	PermitID     string    `json:"permit_id,omitempty"`
	LaunchID     string    `json:"launch_id,omitempty"`
	Reason       string    `json:"reason,omitempty"`
}

func ScanHealth(ctx context.Context, db *statestore.DB, r PermitHealth) (PermitHealth, error) {
	now := r.CapturedAt
	// Only live permits count toward the cap. A deadline still bounds the full scan.
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	err := db.ScanComplete(ctx, "executor/permits/", func(k string, raw []byte) error {
		var s Snapshot
		if len(raw) > 8192 || json.Unmarshal(raw, &s) != nil || !ValidPin(s.Pin) || k != Key(s.Pin) || s.Revision == 0 {
			r.Unknown++
			return nil
		}
		if s.State == "FENCED" {
			r.Checked++
			return nil
		}
		if s.State != "ACTIVE" && s.State != "REVOKING" {
			r.Unknown++
			return nil
		}
		if r.Pending >= ScanLimit {
			r.Truncated = true
			return errHealthScanFull
		}
		r.Checked++
		r.Pending++
		if s.CreatedAt.IsZero() || s.CreatedAt.After(now.Add(time.Second)) {
			r.Unknown++
			return nil
		}
		if now.Sub(s.CreatedAt) > time.Duration(r.LimitSeconds)*time.Second {
			r.Overdue++
			if r.PermitID == "" {
				r.PermitID = s.Pin.PermitID
				if len(s.Launches) > 0 && ValidID(s.Launches[0].ID) {
					r.LaunchID = s.Launches[0].ID
				}
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errHealthScanFull) {
		return r, err
	}
	switch {
	case r.Overdue > 0:
		r.State = "degraded"
	case r.Unknown > 0 || r.Truncated:
		r.State = "unknown"
	}
	return r, nil
}
