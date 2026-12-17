package stalepermit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"sort"
	"time"

	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/statestore"
)

const maxStalePermits = 32

var digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")

type Entry struct {
	Pin          permitrecord.Pin `json:"pin"`
	RecordSHA256 string           `json:"record_sha256"`
}
type Plan struct {
	Permits []Entry `json:"permits"`
}
type PreviewResult struct {
	Plan    Plan `json:"plan"`
	Skipped int  `json:"skipped"`
}
type Result struct {
	Reconciled int `json:"reconciled"`
}
type stalePermitAudit struct {
	Entry         Entry     `json:"entry"`
	Before        []byte    `json:"before"`
	Authorization string    `json:"authorization"`
	ReconciledAt  time.Time `json:"reconciled_at"`
	AfterSHA256   string    `json:"after_sha256"`
}

func recordHash(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }
func staleAuditKey(p Entry) string {
	return "executor/stale-permit-audit/" + p.Pin.PermitID + "-" + p.RecordSHA256 + ".json"
}

func ValidPlan(p Plan) bool {
	if len(p.Permits) == 0 || len(p.Permits) > maxStalePermits {
		return false
	}
	previous := ""
	for _, entry := range p.Permits {
		if !permitrecord.ValidPin(entry.Pin) || entry.Pin.PermitID <= previous || !digestPattern.MatchString(entry.RecordSHA256) {
			return false
		}
		previous = entry.Pin.PermitID
	}
	return true
}

// ReadRecord reads the authoritative permit and validates its generation binding.
type ReadRecord func(context.Context, permitrecord.Pin) (permitrecord.Snapshot, []byte, error)

// Proof checks whether the recorded permit can be safely fenced.
type Proof func(context.Context, permitrecord.Snapshot, time.Time) error

func previewRefusal(code, message string) *failure.Error {
	e := failure.RejectedAs(failure.EvidenceMissing, code, "stalepermit.preview", message, nil)
	e.NextSafeAction = failure.Action{Tool: "health_snapshot", Arguments: map[string]any{}}
	return e
}

func Preview(ctx context.Context, db *statestore.DB, read ReadRecord, now time.Time, proof Proof) (PreviewResult, error) {
	out := PreviewResult{Plan: Plan{Permits: []Entry{}}}
	if db == nil || read == nil || proof == nil {
		return out, previewRefusal("PERMIT_AUTHORITY_UNAVAILABLE", "executor permit authority unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	// Terminal history is checked in pages and cannot crowd live permits out.
	var pins []permitrecord.Pin
	err := db.ScanComplete(ctx, permitrecord.Prefix, func(k string, raw []byte) error {
		var stored permitrecord.Snapshot
		if len(raw) > 8192 || json.Unmarshal(raw, &stored) != nil || !permitrecord.ValidPin(stored.Pin) ||
			k != permitrecord.Key(stored.Pin) || stored.Revision == 0 {
			return previewRefusal("PERMIT_RECORD_UNREADABLE", "executor permit record has invalid identity or revision")
		}
		switch stored.State {
		case "FENCED":
		case "ACTIVE", "REVOKING":
			if len(pins) == permitrecord.ScanLimit {
				return previewRefusal("PERMIT_ACTIVE_WINDOW_FULL", "too many nonterminal executor permits to verify")
			}
			pins = append(pins, stored.Pin)
		default:
			return previewRefusal("PERMIT_RECORD_UNREADABLE", "executor permit record has invalid state")
		}
		return nil
	})
	if err != nil {
		if failure.Details(err) != nil {
			return out, err
		}
		return out, previewRefusal("PERMIT_AUTHORITY_SCAN_FAILED", "executor permit history could not be verified within the read budget")
	}
	for _, pin := range pins {
		s, b, err := read(ctx, pin)
		if err != nil {
			return out, previewRefusal("PERMIT_RECORD_READ_FAILED", "a nonterminal executor permit could not be read")
		}
		if s.State == "FENCED" {
			continue
		}
		if proof(ctx, s, now) != nil {
			if ctx.Err() != nil {
				return out, previewRefusal("PERMIT_PROBE_TIMEOUT", "executor unit and process proof exceeded the read budget")
			}
			out.Skipped++
			continue
		}
		out.Plan.Permits = append(out.Plan.Permits, Entry{Pin: s.Pin, RecordSHA256: recordHash(b)})
		if len(out.Plan.Permits) == maxStalePermits {
			break
		}
	}
	sort.Slice(out.Plan.Permits, func(i, j int) bool { return out.Plan.Permits[i].Pin.PermitID < out.Plan.Permits[j].Pin.PermitID })
	return out, nil
}

func staleEntry(ctx context.Context, db *statestore.DB, read ReadRecord, entry Entry, now time.Time, proof Proof) (permitrecord.Snapshot, []byte, bool, error) {
	s, raw, err := read(ctx, entry.Pin)
	if err != nil {
		return s, nil, false, err
	}
	if s.State == "FENCED" {
		audit, err := db.GetContext(ctx, staleAuditKey(entry))
		var a stalePermitAudit
		if err != nil || json.Unmarshal(audit, &a) != nil || a.Entry != entry || recordHash(a.Before) != entry.RecordSHA256 || a.AfterSHA256 != recordHash(raw) || a.Authorization == "" || a.ReconciledAt.IsZero() {
			return s, nil, false, failure.ErrHold
		}
		return s, raw, true, nil
	}
	if len(raw) > 8192 || recordHash(raw) != entry.RecordSHA256 || proof(ctx, s, now) != nil {
		return s, nil, false, failure.ErrHold
	}
	return s, raw, false, nil
}

// Reconcile acquires every permit's admission lock in plan order before applying.
func Reconcile(ctx context.Context, db *statestore.DB, read ReadRecord, withLock func(context.Context, permitrecord.Pin, func() error) error, p Plan, authorization string, proof Proof) (Result, error) {
	if !ValidPlan(p) || authorization == "" || withLock == nil || db == nil || read == nil || proof == nil {
		return Result{}, failure.ErrHold
	}
	var out Result
	var locked func(int) error
	locked = func(index int) error {
		if index < len(p.Permits) {
			return withLock(ctx, p.Permits[index].Pin, func() error { return locked(index + 1) })
		}
		var err error
		out, err = reconcileLocked(ctx, db, read, p, authorization, time.Now().UTC(), proof)
		return err
	}
	err := locked(0)
	return out, err
}

// reconcileLocked requires the caller to hold the admission locks for the plan.
func reconcileLocked(ctx context.Context, db *statestore.DB, read ReadRecord, p Plan, authorization string, now time.Time, proof Proof) (Result, error) {
	out := Result{}
	for _, entry := range p.Permits {
		if _, _, _, err := staleEntry(ctx, db, read, entry, now, proof); err != nil {
			return out, err
		}
	}
	for _, entry := range p.Permits {
		s, raw, done, err := staleEntry(ctx, db, read, entry, now, proof)
		if err != nil {
			return out, err
		}
		if done {
			out.Reconciled++
			continue
		}
		if s.Revision == ^uint64(0) {
			return out, failure.ErrHold
		}
		s.State = "FENCED"
		s.Revision++
		for i := range s.Launches {
			if s.Launches[i].Identity == nil {
				s.Launches[i].State = "ABANDONED"
			} else {
				s.Launches[i].State = "FENCED"
			}
		}
		replacement, err := json.Marshal(s)
		if err != nil {
			return out, err
		}
		audit, err := json.Marshal(stalePermitAudit{Entry: entry, Before: raw, Authorization: authorization, ReconciledAt: now, AfterSHA256: recordHash(replacement)})
		if err != nil {
			return out, err
		}
		ok, err := db.ReplaceWithJournal(permitrecord.Key(entry.Pin), raw, replacement, staleAuditKey(entry), audit)
		if err != nil {
			return out, err
		}
		if !ok {
			return out, failure.ErrHold
		}
		out.Reconciled++
	}
	return out, nil
}
