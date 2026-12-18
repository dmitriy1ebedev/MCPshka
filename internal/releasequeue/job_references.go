package releasequeue

import (
	"context"
	"encoding/json"

	"mcpshka/internal/statestore"
)

func KeepJobReferences(ctx context.Context, db *statestore.DB, refs map[string]bool) error {
	return db.ScanContext(ctx, Prefix, func(_ string, raw []byte) error {
		var i Item
		if err := json.Unmarshal(raw, &i); err != nil {
			return err
		}
		if i.CardJob != "" {
			refs[i.CardJob] = true
		}
		return nil
	})
}
