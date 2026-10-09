package diagprovider

import (
	"context"
	"errors"
	"fmt"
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
type Provider struct {
	mu      sync.Mutex
	backend Backend
	runs    map[string]string
}

func New(b Backend) *Provider { return &Provider{backend: b, runs: map[string]string{}} }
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
	if s.Target == "" || s.Reason == "" || s.Risk == "" || s.Duration <= 0 || s.Duration > 10*time.Minute || s.MaxBytes < 1 || s.MaxBytes > 1<<20 || s.MaxCPUPercent < 1 || s.MaxCPUPercent > 50 || s.MaxMemoryBytes < 1 || s.MaxMemoryBytes > 256<<20 {
		return ErrUnsafe
	}
	return nil
}
func (p *Provider) Start(ctx context.Context, key string, s Scope) (string, error) {
	if key == "" {
		return "", ErrUnsafe
	}
	if e := validate(s); e != nil {
		return "", e
	}
	if _, e := p.Health(ctx); e != nil {
		return "", e
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if id, ok := p.runs[key]; ok {
		if id == "" {
			return "", ErrUnknown
		}
		return id, nil
	}
	p.runs[key] = ""
	id, e := p.backend.Start(ctx, key, s)
	if e != nil {
		return "", fmt.Errorf("%w: %v", ErrUnknown, e)
	}
	if id == "" {
		return "", ErrUnknown
	}
	p.runs[key] = id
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
	if len(st.Evidence.Data) > 1<<20 {
		return Status{}, ErrUnsafe
	}
	if len(st.Evidence.Data) > 0 {
		if st.Evidence.Source == "" || st.Evidence.Provenance == "" || st.Evidence.CapturedAt.IsZero() {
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
