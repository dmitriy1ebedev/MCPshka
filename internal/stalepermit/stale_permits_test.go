package stalepermit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/statestore"
)

type staleFixtureStore struct {
	db *statestore.DB
}

func staleFixture(t *testing.T) (staleFixtureStore, permitrecord.Pin) {
	t.Helper()
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	s := staleFixtureStore{db: db}
	p := permitrecord.Pin{PermitID: strings.Repeat("a", 32), LeaseID: strings.Repeat("b", 32), ExecutionID: strings.Repeat("c", 32), Generation: 1}
	s.put(t, permitrecord.Snapshot{Pin: p, Revision: 1, State: "ACTIVE"})
	return s, p
}

func (s staleFixtureStore) put(t *testing.T, record permitrecord.Snapshot) {
	t.Helper()
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.db.Put(permitrecord.Key(record.Pin), raw); err != nil {
		t.Fatal(err)
	}
}

func (s staleFixtureStore) read(ctx context.Context, pin permitrecord.Pin) (permitrecord.Snapshot, []byte, error) {
	var record permitrecord.Snapshot
	raw, err := s.db.GetContext(ctx, permitrecord.Key(pin))
	if err != nil {
		return record, nil, err
	}
	err = json.Unmarshal(raw, &record)
	return record, raw, err
}

func (s staleFixtureStore) preview(ctx context.Context, now time.Time, proof Proof) (PreviewResult, error) {
	return Preview(ctx, s.db, s.read, now, proof)
}

func staleProof(_ context.Context, s permitrecord.Snapshot, _ time.Time) error {
	if s.State != "ACTIVE" && s.State != "REVOKING" {
		return failure.ErrHold
	}
	return nil
}

func TestStalePermitsPreviewPastFencedHistory(t *testing.T) {
	c, pin := staleFixture(t)
	for i := 1; i <= permitrecord.ScanLimit; i++ {
		historical := pin
		historical.PermitID = fmt.Sprintf("%032x", i)
		c.put(t, permitrecord.Snapshot{Pin: historical, State: "FENCED", Revision: 2})
	}
	got, err := c.preview(context.Background(), time.Now(), staleProof)
	if err != nil || len(got.Plan.Permits) != 1 || got.Plan.Permits[0].Pin != pin {
		t.Fatalf("preview after fenced history: %+v, %v", got, err)
	}

	c.put(t, permitrecord.Snapshot{Pin: pin, State: "unknown", Revision: 3})
	_, err = c.preview(context.Background(), time.Now(), staleProof)
	refusal := failure.Details(err)
	if refusal == nil || !refusal.NoEffect || refusal.Code != "PERMIT_RECORD_UNREADABLE" ||
		refusal.Class == failure.OwnerBusy || refusal.NextSafeAction.Tool != "health_snapshot" {
		t.Fatalf("unverifiable preview: %v", err)
	}
}

func TestStalePermitsPreviewReadOnlyAndAuditedReplay(t *testing.T) {
	c, p := staleFixture(t)
	ctx := context.Background()
	now := time.Now()
	// This legacy unresolved intent has no created_at and no registered identity.
	c.put(t, permitrecord.Snapshot{Pin: p, Revision: 2, State: "ACTIVE", Launches: []permitrecord.Launch{{ID: strings.Repeat("d", 32), State: "LAUNCH_INTENT"}}})
	_, before, _ := c.read(ctx, p)
	preview, err := c.preview(ctx, now, staleProof)
	if err != nil || len(preview.Plan.Permits) != 1 || preview.Plan.Permits[0].RecordSHA256 != recordHash(before) {
		t.Fatal(preview, err)
	}
	_, after, _ := c.read(ctx, p)
	if string(after) != string(before) {
		t.Fatal("preview changed permit")
	}
	audits, err := c.db.ListPage(ctx, "executor/stale-permit-audit/", "", 128)
	if err != nil || len(audits) != 0 {
		t.Fatal("preview wrote audit", err)
	}
	result, err := reconcileLocked(ctx, c.db, c.read, preview.Plan, "admin-session:test:generation:1", now, staleProof)
	if err != nil || result.Reconciled != 1 {
		t.Fatal(result, err)
	}
	s, afterFence, err := c.read(ctx, p)
	if err != nil || s.State != "FENCED" || s.Launches[0].State != "ABANDONED" || s.Result != nil {
		t.Fatal(s, err)
	}
	raw, err := c.db.GetContext(ctx, staleAuditKey(preview.Plan.Permits[0]))
	var audit stalePermitAudit
	if err != nil || json.Unmarshal(raw, &audit) != nil || audit.Entry != preview.Plan.Permits[0] || recordHash(audit.Before) != recordHash(before) || audit.Authorization != "admin-session:test:generation:1" || !audit.ReconciledAt.Equal(now) || audit.AfterSHA256 != recordHash(afterFence) {
		t.Fatal("missing exact audit", err)
	}
	result, err = reconcileLocked(ctx, c.db, c.read, preview.Plan, "admin-session:test:generation:1", now, func(context.Context, permitrecord.Snapshot, time.Time) error {
		t.Fatal("replayed OS effect")
		return failure.ErrHold
	})
	if err != nil || result.Reconciled != 1 {
		t.Fatal("not restart-idempotent", result, err)
	}
}

func TestStalePermitsRejectChangedPinLiveProofAndJournalCollision(t *testing.T) {
	for _, kind := range []string{"changed", "live", "recheck", "collision"} {
		t.Run(kind, func(t *testing.T) {
			c, p := staleFixture(t)
			ctx := context.Background()
			now := time.Now()
			preview, err := c.preview(ctx, now, staleProof)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			proof := func(ctx context.Context, s permitrecord.Snapshot, now time.Time) error {
				calls++
				if kind == "live" || kind == "recheck" && calls > 1 {
					return failure.ErrHold
				}
				return staleProof(ctx, s, now)
			}
			if kind == "changed" {
				c.put(t, permitrecord.Snapshot{Pin: p, Revision: 2, State: "REVOKING"})
			}
			if kind == "collision" {
				if _, err := c.db.PutIfAbsent(staleAuditKey(preview.Plan.Permits[0]), []byte("occupied")); err != nil {
					t.Fatal(err)
				}
			}
			_, before, _ := c.read(ctx, p)
			if _, err := reconcileLocked(ctx, c.db, c.read, preview.Plan, "admin-session:test", now, proof); !errors.Is(err, failure.ErrHold) {
				t.Fatal("unsafe apply accepted", err)
			}
			_, after, _ := c.read(ctx, p)
			if string(after) != string(before) {
				t.Fatal("refusal changed record")
			}
		})
	}
}

func TestStalePermitsAllPinsCheckedBeforeFirstWrite(t *testing.T) {
	c, p := staleFixture(t)
	ctx := context.Background()
	now := time.Now()
	second := p
	second.PermitID = strings.Repeat("f", 32)
	second.Generation++
	c.put(t, permitrecord.Snapshot{Pin: second, Revision: 1, State: "ACTIVE"})
	preview, err := c.preview(ctx, now, staleProof)
	if err != nil {
		t.Fatal(err)
	}
	c.put(t, permitrecord.Snapshot{Pin: second, Revision: 2, State: "REVOKING"})
	order := []permitrecord.Pin{p, second}
	acquired, held := 0, 0
	withLock := func(_ context.Context, pin permitrecord.Pin, fn func() error) error {
		if acquired >= len(order) || pin != order[acquired] || held != acquired {
			t.Fatal("permit locks acquired out of order", pin)
		}
		acquired++
		held++
		defer func() { held-- }()
		return fn()
	}
	read := func(ctx context.Context, pin permitrecord.Pin) (permitrecord.Snapshot, []byte, error) {
		if held != len(order) {
			t.Fatal("record read before all permit locks were held")
		}
		return c.read(ctx, pin)
	}
	if _, err := Reconcile(ctx, c.db, read, withLock, preview.Plan, "admin-session:test", staleProof); !errors.Is(err, failure.ErrHold) {
		t.Fatal("changed second record accepted", err)
	}
	if acquired != len(order) || held != 0 {
		t.Fatal("permit locks were not acquired and released", acquired, held)
	}
	first, _, _ := c.read(ctx, p)
	if first.State != "ACTIVE" {
		t.Fatal("partial apply before validating all pins")
	}
}

func TestStalePermitsSkipsUnprovableAndValidatesPlan(t *testing.T) {
	c, _ := staleFixture(t)
	preview, err := c.preview(context.Background(), time.Now(), func(context.Context, permitrecord.Snapshot, time.Time) error { return failure.ErrHold })
	if err != nil || preview.Skipped != 1 || len(preview.Plan.Permits) != 0 {
		t.Fatal(preview, err)
	}
	p, _ := c.preview(context.Background(), time.Now(), staleProof)
	duplicate := Plan{Permits: append(p.Plan.Permits, p.Plan.Permits...)}
	if ValidPlan(duplicate) || ValidPlan(Plan{}) {
		t.Fatal("invalid plan accepted")
	}
}
