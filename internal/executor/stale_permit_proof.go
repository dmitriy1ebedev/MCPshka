package executor

import (
	"context"
	"time"

	"mcpshka/internal/stalepermit"
)

func proveStalePermit(ctx context.Context, s Snapshot, now time.Time) error {
	return stalepermit.Prove(ctx, s, now, func(id string) (Pin, []string, error) {
		m, err := readSealedManifest(id, true)
		if err != nil {
			return Pin{}, nil, err
		}
		runs := make([]string, 0, len(m.Runs))
		for id := range m.Runs {
			runs = append(runs, id)
		}
		return m.Pin, runs, nil
	})
}
