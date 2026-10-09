package diagprovider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

var ErrIncompatible = errors.New("DIAG protocol incompatible")
var ErrUnsafe = errors.New("DIAG investigation outside read-only bounds")
var ErrUnknown = errors.New("DIAG run UNKNOWN: reconcile before retry")

type Capabilities struct {
	Protocol int
	Version  string
	Health   string
	ReadOnly bool
}
type Scope struct {
	Target, Reason string
	Risk           string
	Duration       time.Duration
	MaxBytes       int
	MaxCPUPercent  int
	MaxMemoryBytes int
}
type Evidence struct {
	Source, RunID, Version, Provenance string
	CapturedAt                         time.Time
	Data                               []byte
	Untrusted                          bool
}
type Status struct {
	RunID, State string
	Evidence     Evidence
}
type Backend interface {
	Capabilities(context.Context) (Capabilities, error)
	Start(context.Context, string, Scope) (string, error)
	Status(context.Context, string) (Status, error)
	Cancel(context.Context, string) error
}
type runEntry struct {
	ID        string `json:"id"`
	ScopeHash string `json:"scope_hash"`
}

func scopeHash(s Scope) string {
	b, _ := json.Marshal(s)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

type Provider struct {
	mu      sync.Mutex
	backend Backend
	runs    map[string]runEntry
	ledger  string
}

func New(b Backend) *Provider { return &Provider{backend: b, runs: map[string]runEntry{}} }

// NewDurable stores an UNKNOWN intent before contacting DIAG. A lost response is
// never automatically replayed, including after a process restart.
func NewDurable(b Backend, path string) (*Provider, error) {
	if path == "" {
		return nil, ErrUnsafe
	}
	p := New(b)
	p.ledger = path
	data, e := os.ReadFile(path)
	if os.IsNotExist(e) {
		return p, nil
	}
	if e != nil {
		return nil, e
	}
	if len(data) > 1<<20 {
		return nil, ErrUnsafe
	}
	if e = json.Unmarshal(data, &p.runs); e != nil {
		// Legacy ledgers lack a scope binding. Preserve their run IDs but fail
		// closed on replay rather than accepting an unrelated request.
		var legacy map[string]string
		if e = json.Unmarshal(data, &legacy); e != nil {
			return nil, e
		}
		p.runs = map[string]runEntry{}
		for k, id := range legacy {
			p.runs[k] = runEntry{ID: id}
		}
	}
	if p.runs == nil {
		p.runs = map[string]runEntry{}
	}
	for k, v := range p.runs {
		if len(k) == 0 || len(k) > 128 || len(v.ID) > 256 ||
			(v.ScopeHash != "" && (len(v.ScopeHash) != 64 || !isHex(v.ScopeHash))) {
			return nil, ErrUnsafe
		}
	}
	return p, nil
}
func isHex(s string) bool {
	_, e := hex.DecodeString(s)
	return e == nil
}
func (p *Provider) persist() error {
	if p.ledger == "" {
		return nil
	}
	data, e := json.Marshal(p.runs)
	if e != nil {
		return e
	}
	if len(data) > 1<<20 {
		return ErrUnsafe
	}
	dir := filepath.Dir(p.ledger)
	if e = os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	f, e := os.CreateTemp(dir, ".diag-runs-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	if e = f.Chmod(0600); e != nil {
		f.Close()
		return e
	}
	if _, e = f.Write(data); e != nil {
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
	if e = os.Rename(f.Name(), p.ledger); e != nil {
		return e
	}
	d, e := os.Open(dir)
	if e == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
func (p *Provider) Health(ctx context.Context) (Capabilities, error) {
	c, e := p.backend.Capabilities(ctx)
	if e != nil {
		return c, e
	}
	if c.Protocol != 1 || !c.ReadOnly {
		return c, ErrIncompatible
	}
	return c, nil
}
func validate(s Scope) error {
	if s.Target == "" || len(s.Target) > 256 || s.Reason == "" || len(s.Reason) > 512 || s.Risk == "" || len(s.Risk) > 128 || s.Duration <= 0 || s.Duration > 10*time.Minute || s.MaxBytes < 1 || s.MaxBytes > 1<<20 || s.MaxCPUPercent < 1 || s.MaxCPUPercent > 50 || s.MaxMemoryBytes < 1 || s.MaxMemoryBytes > 256<<20 {
		return ErrUnsafe
	}
	return nil
}
func (p *Provider) Start(ctx context.Context, key string, s Scope) (string, error) {
	if len(key) == 0 || len(key) > 128 {
		return "", ErrUnsafe
	}
	if e := validate(s); e != nil {
		return "", e
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	digest := scopeHash(s)
	if prior, ok := p.runs[key]; ok {
		if prior.ScopeHash == "" {
			return "", ErrUnknown
		}
		if prior.ScopeHash != digest {
			return "", ErrUnsafe
		}
		if prior.ID == "" {
			return "", ErrUnknown
		}
		return prior.ID, nil
	}
	if _, e := p.Health(ctx); e != nil {
		return "", e
	}
	p.runs[key] = runEntry{ScopeHash: digest}
	if e := p.persist(); e != nil {
		delete(p.runs, key)
		return "", e
	}
	id, e := p.backend.Start(ctx, key, s)
	if e != nil {
		return "", fmt.Errorf("%w: %v", ErrUnknown, e)
	}
	if id == "" || len(id) > 256 {
		return "", ErrUnknown
	}
	p.runs[key] = runEntry{ID: id, ScopeHash: digest}
	if e := p.persist(); e != nil {
		p.runs[key] = runEntry{ScopeHash: digest}
		return "", fmt.Errorf("%w: %v", ErrUnknown, e)
	}
	return id, nil
}
func (p *Provider) Status(ctx context.Context, id string) (Status, error) {
	if id == "" {
		return Status{}, ErrUnsafe
	}
	st, e := p.backend.Status(ctx, id)
	if e != nil {
		return st, e
	}
	if st.RunID != id || (st.Evidence.RunID != "" && st.Evidence.RunID != id) {
		return Status{}, ErrUnsafe
	}
	if len(st.Evidence.Data) > 1<<20 {
		return Status{}, ErrUnsafe
	}
	if len(st.Evidence.Data) > 0 {
		if st.Evidence.Source == "" || st.Evidence.Provenance == "" || st.Evidence.CapturedAt.IsZero() || st.Evidence.CapturedAt.After(time.Now().Add(time.Minute)) {
			return Status{}, ErrUnsafe
		}
		st.Evidence.Untrusted = true
	}
	return st, nil
}
func (p *Provider) Cancel(ctx context.Context, id string) error {
	if id == "" {
		return ErrUnsafe
	}
	return p.backend.Cancel(ctx, id)
}
