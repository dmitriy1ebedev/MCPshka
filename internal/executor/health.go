package executor

import (
	"context"
	"time"

	"mcpshka/internal/permitrecord"
)

const maxHealthPermits = permitrecord.ScanLimit

type PermitHealth = permitrecord.PermitHealth

// Health bounds authority reads. Incomplete scans and legacy records without an
// age stay UNKNOWN; terminal history cannot turn an unobserved permit green.
func (c *Controller) Health(ctx context.Context, now time.Time) (PermitHealth, error) {
	r := PermitHealth{State: "ok", CapturedAt: now, LimitSeconds: 3660}
	if c.db == nil {
		return r, ErrHold
	}
	return permitrecord.ScanHealth(ctx, c.db, r)
}

// HealthAuthority exposes no pins, source, commands, credentials or worker output.
func HealthAuthority(ctx context.Context) (PermitHealth, error) {
	c, err := openAuthority(ctx, true)
	if err != nil {
		return PermitHealth{}, err
	}
	return c.Health(ctx, time.Now().UTC())
}
