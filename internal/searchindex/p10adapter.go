package searchindex

import (
	"context"
	"encoding/json"
	"time"

	"mcpshka/internal/knowledge"
)

// P10Source adapts the authoritative P10 store. It only indexes explicitly
// exportable fields, never secret or non-exportable values.
type P10Source struct {
	Store    *knowledge.Store
	MaxBytes int
}

func (s P10Source) Snapshot(ctx context.Context, maxRecords int) ([]Record, error) {
	if s.Store == nil {
		return nil, ErrNoSource
	}
	maxBytes := s.MaxBytes
	if maxBytes == 0 {
		maxBytes = DefaultMaxBytes
	}
	if maxBytes < 1 || maxBytes > DefaultMaxBytes {
		return nil, ErrInvalidBudget
	}
	rs, err := s.Store.SnapshotExported(ctx, maxRecords, maxBytes)
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(rs))
	for _, r := range rs {
		b, err := json.Marshal(r.Fields)
		if err != nil {
			return nil, err
		}
		out = append(out, Record{
			ID: r.ID, Kind: r.Kind, Project: r.Scope, Text: string(b),
			Source: r.Source, Revision: r.Timestamp.UTC().Format(time.RFC3339Nano),
			EvidenceRefs: append([]string(nil), r.EvidenceRefs...),
			Confidence:   r.Confidence, Timestamp: r.Timestamp,
			Artifact: r.Provenance,
		})
	}
	return out, nil
}
