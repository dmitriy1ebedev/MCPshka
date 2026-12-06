package jobretention

import (
	"context"
	"time"

	"mcpshka/internal/cardlane/train"
	"mcpshka/internal/evidence"
	"mcpshka/internal/issues"
	"mcpshka/internal/releasequeue"
	"mcpshka/internal/statestore"
)

func References(db *statestore.DB, leaseRefs func() (map[string]bool, error)) func() (map[string]bool, error) {
	return func() (map[string]bool, error) {
		if db == nil {
			return nil, nil
		}
		refs, err := leaseRefs()
		if err != nil || refs == nil {
			return refs, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := issues.NewStore(issues.DefaultPath).KeepJobReferences(refs); err != nil {
			return nil, err
		}
		if err := evidence.KeepJobReferences(refs); err != nil {
			return nil, err
		}
		if err := releasequeue.KeepJobReferences(ctx, db, refs); err != nil {
			return nil, err
		}
		if err := (train.Journal{DB: db}).KeepJobReferences(ctx, refs); err != nil {
			return nil, err
		}
		return refs, nil
	}
}
