package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const MaxBytes = 4 << 20

var ErrInvalid = errors.New("invalid provenance or metadata")
var ErrLimit = errors.New("knowledge budget exceeded")
var ErrMissing = errors.New("record missing")

type Field struct {
	Value  string
	Secret bool
	Export bool
}
type Record struct {
	ID, Kind, Source, Scope, Provenance, Confidence, Freshness, SupersededBy string
	Timestamp                                                                time.Time
	EvidenceRefs                                                             []string
	Fields                                                                   map[string]Field
}
type Store struct {
	mu      sync.RWMutex
	path    string
	records map[string]Record
}

func valid(r Record) error {
	if r.ID == "" || r.Kind == "" || r.Source == "" || r.Scope == "" || r.Provenance == "" || r.Timestamp.IsZero() || len(r.Fields) == 0 {
		return ErrInvalid
	}
	b, _ := json.Marshal(r)
	if len(b) > 65536 {
		return ErrLimit
	}
	return nil
}
func Open(path string) (*Store, error) {
	s := &Store{path: path, records: map[string]Record{}}
	b, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return s, nil
	}
	if e != nil {
		return nil, e
	}
	if len(b) > MaxBytes {
		return nil, ErrLimit
	}
	var rs []Record
	if e = json.Unmarshal(b, &rs); e != nil {
		return nil, e
	}
	for _, r := range rs {
		if e = valid(r); e != nil {
			return nil, e
		}
		if _, ok := s.records[r.ID]; ok {
			return nil, ErrInvalid
		}
		s.records[r.ID] = r
	}
	return s, nil
}
func (s *Store) persist(m map[string]Record) error {
	if len(m) > 10000 {
		return ErrLimit
	}
	a := make([]Record, 0, len(m))
	for _, r := range m {
		a = append(a, r)
	}
	sort.Slice(a, func(i, j int) bool { return a[i].ID < a[j].ID })
	b, e := json.Marshal(a)
	if e != nil {
		return e
	}
	if len(b) > MaxBytes {
		return ErrLimit
	}
	dir := filepath.Dir(s.path)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".knowledge-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e != nil {
		f.Close()
		return e
	}
	if _, e = f.Write(b); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), s.path); e != nil {
		return e
	}
	s.records = m
	return nil
}
func (s *Store) change(fn func(map[string]Record) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := map[string]Record{}
	for k, v := range s.records {
		m[k] = v
	}
	if e := fn(m); e != nil {
		return e
	}
	return s.persist(m)
}
func (s *Store) Add(r Record) error {
	if e := valid(r); e != nil {
		return e
	}
	return s.change(func(m map[string]Record) error {
		if _, ok := m[r.ID]; ok {
			return ErrInvalid
		}
		m[r.ID] = r
		return nil
	})
}
func (s *Store) Update(r Record) error {
	if e := valid(r); e != nil {
		return e
	}
	return s.change(func(m map[string]Record) error {
		if _, ok := m[r.ID]; !ok {
			return ErrMissing
		}
		m[r.ID] = r
		return nil
	})
}
func (s *Store) Inspect(id string) (Record, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	r, ok := s.records[id]
	if !ok {
		return Record{}, ErrMissing
	}
	return r, nil
}
func (s *Store) Supersede(id string, r Record) error {
	if e := valid(r); e != nil {
		return e
	}
	return s.change(func(m map[string]Record) error {
		old, ok := m[id]
		if !ok {
			return ErrMissing
		}
		if _, ok = m[r.ID]; ok {
			return ErrInvalid
		}
		old.SupersededBy = r.ID
		m[id] = old
		m[r.ID] = r
		return nil
	})
}
func (s *Store) Forget(id string) error {
	return s.change(func(m map[string]Record) error {
		if _, ok := m[id]; !ok {
			return ErrMissing
		}
		gone := map[string]bool{id: true}
		for changed := true; changed; {
			changed = false
			for k, r := range m {
				if gone[k] {
					continue
				}
				dep := gone[r.Provenance] || gone[r.SupersededBy]
				for _, v := range r.EvidenceRefs {
					dep = dep || gone[v]
				}
				if dep {
					gone[k] = true
					changed = true
				}
			}
		}
		for k := range gone {
			delete(m, k)
		}
		return nil
	})
}

type Query struct {
	Text, Kind, Scope string
	Limit             int
}

func (s *Store) Search(ctx context.Context, q Query) ([]Record, error) {
	if q.Limit < 1 || q.Limit > 100 {
		return nil, ErrLimit
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.records))
	for k := range s.records {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []Record{}
	for _, k := range keys {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		r := s.records[k]
		if r.SupersededBy != "" || (q.Kind != "" && q.Kind != r.Kind) || (q.Scope != "" && q.Scope != r.Scope) {
			continue
		}
		match := q.Text == ""
		for _, f := range r.Fields {
			if !f.Secret && strings.Contains(strings.ToLower(f.Value), strings.ToLower(q.Text)) {
				match = true
			}
		}
		if match {
			out = append(out, r)
			if len(out) == q.Limit {
				break
			}
		}
	}
	return out, nil
}
func (s *Store) Export() ([]byte, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	a := []Record{}
	for _, r := range s.records {
		r.Fields = map[string]Field{}
		for k, f := range s.records[r.ID].Fields {
			if f.Export && !f.Secret {
				r.Fields[k] = f
			}
		}
		a = append(a, r)
	}
	sort.Slice(a, func(i, j int) bool { return a[i].ID < a[j].ID })
	return json.Marshal(a)
}
func (s *Store) Import(data []byte) error {
	if len(data) > MaxBytes {
		return ErrLimit
	}
	var a []Record
	if e := json.Unmarshal(data, &a); e != nil {
		return e
	}
	return s.change(func(m map[string]Record) error {
		for _, r := range a {
			if e := valid(r); e != nil {
				return e
			}
			if _, ok := m[r.ID]; ok {
				return ErrInvalid
			}
			m[r.ID] = r
		}
		return nil
	})
}

// SnapshotExported is a bounded, coherent read of visible knowledge for P11.
// Only fields explicitly exportable and non-secret may enter a search projection.
// It does not create a second store, and errors rather than truncating.
func (s *Store) SnapshotExported(ctx context.Context, maxRecords, maxBytes int) ([]Record, error) {
	if maxRecords < 1 || maxRecords > 10000 || maxBytes < 1 || maxBytes > MaxBytes {
		return nil, ErrLimit
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	keys := make([]string, 0, len(s.records))
	for k := range s.records {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Record, 0)
	total := 0
	for _, k := range keys {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		r := s.records[k]
		if r.SupersededBy != "" {
			continue
		}
		visible := map[string]Field{}
		for name, f := range r.Fields {
			if f.Export && !f.Secret {
				visible[name] = f
			}
		}
		if len(visible) == 0 {
			continue
		}
		r.Fields = visible
		b, e := json.Marshal(r)
		if e != nil {
			return nil, e
		}
		if len(b) > 65536 || len(b) > maxBytes-total || len(out) >= maxRecords {
			return nil, ErrLimit
		}
		total += len(b)
		out = append(out, r)
	}
	return out, nil
}
