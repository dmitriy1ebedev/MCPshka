package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/stalepermit"
	"mcpshka/internal/statestore"
)

func staleFixture(t *testing.T) (*Controller, Pin) {
	t.Helper()
	db, err := statestore.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	c := New(db)
	p := Pin{PermitID: strings.Repeat("a", 32), LeaseID: strings.Repeat("b", 32), ExecutionID: strings.Repeat("c", 32), Generation: 1}
	if err := c.Create(p); err != nil {
		t.Fatal(err)
	}
	return c, p
}
func staleProof(_ context.Context, s Snapshot, _ time.Time) error {
	if s.State != "ACTIVE" && s.State != "REVOKING" {
		return ErrHold
	}
	return nil
}
func TestStalePermitsPreviewReadOnlyAndAuditedReplay(t *testing.T) {
	c, p := staleFixture(t)
	ctx := context.Background()
	now := time.Now()
	// This legacy unresolved intent has no created_at and no registered identity.
	if err := c.Reserve(ctx, p, strings.Repeat("d", 32)); err != nil {
		t.Fatal(err)
	}
	if err := c.change(ctx, p, func(s *Snapshot) error { s.CreatedAt = time.Time{}; return nil }); err != nil {
		t.Fatal(err)
	}
	_, before, _ := c.read(ctx, p)
	preview, err := previewStalePermits(c, ctx, now, staleProof)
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
	result, err := stalepermit.ReconcileLocked(ctx, c.db, c.read, preview.Plan, "admin-session:test:generation:1", now, staleProof)
	if err != nil || result.Reconciled != 1 {
		t.Fatal(result, err)
	}
	s, afterFence, err := c.read(ctx, p)
	if err != nil || s.State != "FENCED" || s.Launches[0].State != "ABANDONED" || s.Result != nil {
		t.Fatal(s, err)
	}
	raw, err := c.db.GetContext(ctx, staleAuditKey(preview.Plan.Permits[0]))
	var audit struct {
		Entry         StalePermitPin `json:"entry"`
		Before        []byte         `json:"before"`
		Authorization string         `json:"authorization"`
		ReconciledAt  time.Time      `json:"reconciled_at"`
		AfterSHA256   string         `json:"after_sha256"`
	}
	if err != nil || json.Unmarshal(raw, &audit) != nil || audit.Entry != preview.Plan.Permits[0] || recordHash(audit.Before) != recordHash(before) || audit.Authorization != "admin-session:test:generation:1" || !audit.ReconciledAt.Equal(now) || audit.AfterSHA256 != recordHash(afterFence) {
		t.Fatal("missing exact audit", err)
	}
	result, err = stalepermit.ReconcileLocked(ctx, c.db, c.read, preview.Plan, "admin-session:test:generation:1", now, func(context.Context, Snapshot, time.Time) error { t.Fatal("replayed OS effect"); return ErrHold })
	if err != nil || result.Reconciled != 1 {
		t.Fatal("not restart-idempotent", result, err)
	}
	health, err := c.Health(ctx, now)
	if err != nil || health.State != "ok" {
		t.Fatal(health, err)
	}
	if err := c.Reserve(ctx, p, strings.Repeat("e", 32)); !errors.Is(err, ErrHold) {
		t.Fatal("terminal permit relaunched", err)
	}
}
func TestStalePermitsRejectChangedPinLiveProofAndJournalCollision(t *testing.T) {
	for _, kind := range []string{"changed", "live", "recheck", "collision"} {
		t.Run(kind, func(t *testing.T) {
			c, p := staleFixture(t)
			ctx := context.Background()
			now := time.Now()
			preview, err := previewStalePermits(c, ctx, now, staleProof)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			proof := func(ctx context.Context, s Snapshot, now time.Time) error {
				calls++
				if kind == "live" || kind == "recheck" && calls > 1 {
					return ErrHold
				}
				return staleProof(ctx, s, now)
			}
			if kind == "changed" {
				if err := c.Close(ctx, p); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "collision" {
				if _, err := c.db.PutIfAbsent(staleAuditKey(preview.Plan.Permits[0]), []byte("occupied")); err != nil {
					t.Fatal(err)
				}
			}
			_, before, _ := c.read(ctx, p)
			if _, err := stalepermit.ReconcileLocked(ctx, c.db, c.read, preview.Plan, "admin-session:test", now, proof); !errors.Is(err, ErrHold) {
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
	if err := c.Create(second); err != nil {
		t.Fatal(err)
	}
	preview, err := previewStalePermits(c, ctx, now, staleProof)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(ctx, second); err != nil {
		t.Fatal(err)
	}
	if _, err := stalepermit.ReconcileLocked(ctx, c.db, c.read, preview.Plan, "admin-session:test", now, staleProof); err == nil {
		t.Fatal("changed second record accepted")
	}
	first, _, _ := c.read(ctx, p)
	if first.State != "ACTIVE" {
		t.Fatal("partial apply before validating all pins")
	}
}
func TestStalePermitsSkipsUnprovableAndValidatesPlan(t *testing.T) {
	c, _ := staleFixture(t)
	preview, err := previewStalePermits(c, context.Background(), time.Now(), func(context.Context, Snapshot, time.Time) error { return ErrHold })
	if err != nil || preview.Skipped != 1 || len(preview.Plan.Permits) != 0 {
		t.Fatal(preview, err)
	}
	p, _ := previewStalePermits(c, context.Background(), time.Now(), staleProof)
	duplicate := StalePermitPlan{Permits: append(p.Plan.Permits, p.Plan.Permits...)}
	if ValidStalePermitPlan(duplicate) || ValidStalePermitPlan(StalePermitPlan{}) {
		t.Fatal("invalid plan accepted")
	}
	if os.Geteuid() != 0 {
		if _, err := ReconcileStalePermitsAuthority(context.Background(), p.Plan, "fake"); !errors.Is(err, ErrHold) {
			t.Fatal("unprivileged authority mutation")
		}
	}
}
func previewStalePermits(c *Controller, ctx context.Context, now time.Time, proof stalepermit.Proof) (StalePermitPreview, error) {
	return stalepermit.Preview(ctx, c.db, c.read, now, proof)
}

func staleAuditKey(p StalePermitPin) string {
	return "executor/stale-permit-audit/" + p.Pin.PermitID + "-" + p.RecordSHA256 + ".json"
}

func recordHash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
