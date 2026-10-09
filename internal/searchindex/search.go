// Package searchindex provides bounded, read-only retrieval over P10-supplied records.
// It owns no durable knowledge store. The P10 adapter supplies records and revisions.
package searchindex

import (
	"context"
	"errors"
	"sort"
	"strings"
)

type Record struct {
	ID         string
	Kind       string
	Project    string
	Text       string
	Source     string
	Revision   string
	Superseded bool
}
type Query struct {
	Text    string
	Kind    string
	Project string
	Limit   int
}
type Hit struct {
	Record Record
	Score  int
}
type Source interface {
	Snapshot(context.Context, int) ([]Record, error)
}

var ErrInvalidLimit = errors.New("searchindex: limit must be between 1 and 100")
var ErrInvalidBudget = errors.New("searchindex: budget must be between 1 and 10000")
var ErrNoSource = errors.New("searchindex: missing P10 source")

// Search caps both input scanned and output returned. A caller must pass an
// explicit scan budget; results cannot silently escape their source provenance.
func Search(ctx context.Context, src Source, q Query, budget int) ([]Hit, error) {
	if src == nil {
		return nil, ErrNoSource
	}
	if q.Limit < 1 || q.Limit > 100 {
		return nil, ErrInvalidLimit
	}
	if budget < 1 || budget > 10000 {
		return nil, ErrInvalidBudget
	}
	records, err := src.Snapshot(ctx, budget)
	if err != nil {
		return nil, err
	}
	if len(records) > budget {
		records = records[:budget]
	}
	terms := strings.Fields(strings.ToLower(q.Text))
	hits := make([]Hit, 0)
	for _, r := range records {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if r.ID == "" || r.Source == "" || r.Superseded {
			continue
		}
		if q.Kind != "" && r.Kind != q.Kind {
			continue
		}
		if q.Project != "" && r.Project != q.Project {
			continue
		}
		body := strings.ToLower(r.Text)
		score := 0
		matched := true
		for _, term := range terms {
			if !strings.Contains(body, term) {
				matched = false
				break
			}
			score += strings.Count(body, term)
		}
		if matched {
			hits = append(hits, Hit{Record: r, Score: score})
		}
	}
	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].Record.ID < hits[j].Record.ID
	})
	if len(hits) > q.Limit {
		hits = hits[:q.Limit]
	}
	return hits, nil
}
