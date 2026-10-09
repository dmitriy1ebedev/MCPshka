// Package searchindex provides bounded, read-only retrieval over P10-supplied records.
// It owns no durable knowledge store. The P10 adapter supplies records and revisions.
package searchindex

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type Record struct {
	ID           string
	Kind         string
	Project      string
	Text         string
	Source       string
	Revision     string
	Artifact     string
	Device       string
	EvidenceRefs []string
	Confidence   string
	Timestamp    time.Time
	Superseded   bool
}
type Query struct {
	Text     string
	Kind     string
	Project  string
	Artifact string
	Device   string
	Limit    int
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
var ErrBudgetExceeded = errors.New("searchindex: byte or record budget exceeded")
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
	if len(q.Text) > 4096 || len(q.Kind) > 256 || len(q.Project) > 256 || len(q.Artifact) > 256 || len(q.Device) > 256 {
		return nil, ErrInvalidBudget
	}
	if budget < 1 || budget > 10000 {
		return nil, ErrInvalidBudget
	}
	records, err := src.Snapshot(ctx, budget)
	if err != nil {
		return nil, err
	}
	if len(records) > budget {
		return nil, ErrBudgetExceeded
	}
	if _, err := validateRecords(records, DefaultMaxBytes); err != nil {
		return nil, err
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
		if q.Artifact != "" && r.Artifact != q.Artifact {
			continue
		}
		if q.Device != "" && r.Device != q.Device {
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

// DefaultMaxBytes is the maximum aggregate serialized input size accepted by Search.
const DefaultMaxBytes = 4 << 20
const MaxRecordBytes = 64 << 10

func validateRecords(records []Record, maxBytes int) (int, error) {
	if maxBytes < 1 || maxBytes > DefaultMaxBytes {
		return 0, ErrInvalidBudget
	}
	total := 0
	for _, r := range records {
		b, e := json.Marshal(r)
		if e != nil {
			return 0, e
		}
		if len(b) > MaxRecordBytes || len(b) > maxBytes-total {
			return 0, ErrBudgetExceeded
		}
		total += len(b)
	}
	return total, nil
}

// Index is an ephemeral, deterministic projection, never a second knowledge store.
// Rebuild always reads the P10 Source; the index can be discarded at any time.
type Index struct {
	mu      sync.RWMutex
	records []Record
	digest  string
	bytes   int
}
type Health struct {
	Ready   bool
	Records int
	Bytes   int
	Digest  string
}

func (i *Index) Health() Health {
	if i == nil {
		return Health{}
	}
	i.mu.RLock()
	defer i.mu.RUnlock()
	return Health{Ready: i.digest != "", Records: len(i.records), Bytes: i.bytes, Digest: i.digest}
}

// Reindex is all-or-nothing: on source failure the previous projection remains.
func (i *Index) Reindex(ctx context.Context, src Source, maxRecords, maxBytes int) error {
	if i == nil {
		return errors.New("searchindex: nil index")
	}
	if src == nil {
		return ErrNoSource
	}
	if maxRecords < 1 || maxRecords > 10000 || maxBytes < 1 || maxBytes > DefaultMaxBytes {
		return ErrInvalidBudget
	}
	records, err := src.Snapshot(ctx, maxRecords)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if len(records) > maxRecords {
		return ErrBudgetExceeded
	}
	n, err := validateRecords(records, maxBytes)
	if err != nil {
		return err
	}
	ordered := cloneRecords(records)
	sort.Slice(ordered, func(a, b int) bool { return ordered[a].ID < ordered[b].ID })
	for j, r := range ordered {
		if r.ID == "" || r.Source == "" || r.Revision == "" || r.Timestamp.IsZero() {
			return fmt.Errorf("searchindex: missing provenance at %d", j)
		}
		if j > 0 && r.ID == ordered[j-1].ID {
			return fmt.Errorf("searchindex: duplicate ID %q", r.ID)
		}
	}
	data, err := json.Marshal(ordered)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	i.mu.Lock()
	defer i.mu.Unlock()
	i.records = ordered
	i.bytes = n
	i.digest = hex.EncodeToString(sum[:])
	return nil
}

func cloneRecords(in []Record) []Record {
	out := append([]Record(nil), in...)
	for j := range out {
		out[j].EvidenceRefs = append([]string(nil), in[j].EvidenceRefs...)
	}
	return out
}

type indexSource struct{ records []Record }

func (s indexSource) Snapshot(ctx context.Context, n int) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(s.records) > n {
		return nil, ErrBudgetExceeded
	}
	return s.records, nil
}
func (i *Index) Search(ctx context.Context, q Query) ([]Hit, error) {
	if i == nil {
		return nil, ErrNoSource
	}
	i.mu.RLock()
	if i.digest == "" {
		i.mu.RUnlock()
		return nil, ErrNoSource
	}
	records := cloneRecords(i.records)
	i.mu.RUnlock()
	return Search(ctx, indexSource{records}, q, max(1, len(records)))
}
