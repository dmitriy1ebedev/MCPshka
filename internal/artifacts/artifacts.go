package artifacts

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"sync"
	"time"

	"remoutka/internal/policy"
)

const (
	DefaultTTL       = 10 * time.Minute
	DefaultMaxActive = 128
)

var (
	ErrNotFound = errors.New("artifact not found")
	ErrExpired  = errors.New("artifact expired")
	ErrChanged  = errors.New("artifact changed since ticket creation")
)

type Ticket struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	SourcePath   string    `json:"source_path"`
	Size         int64     `json:"size"`
	ModTime      time.Time `json:"mod_time"`
	ContentType  string    `json:"content_type,omitempty"`
	DownloadPath string    `json:"download_path"`
	ExpiresAt    time.Time `json:"expires_at"`
}

type Manager struct {
	mu        sync.Mutex
	policy    *policy.Policy
	ttl       time.Duration
	maxActive int
	now       func() time.Time
	tickets   map[string]Ticket
}

func New(p *policy.Policy, ttl time.Duration, maxActive int) *Manager {
	if p == nil {
		p = policy.Default()
	}
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if maxActive <= 0 {
		maxActive = DefaultMaxActive
	}
	return &Manager{
		policy: p, ttl: ttl, maxActive: maxActive,
		now: time.Now, tickets: make(map[string]Ticket),
	}
}

func (m *Manager) Create(path string) (Ticket, error) {
	real, err := m.policy.ResolveExisting(path)
	if err != nil {
		return Ticket{}, err
	}
	info, err := os.Stat(real)
	if err != nil {
		return Ticket{}, err
	}
	if !info.Mode().IsRegular() {
		return Ticket{}, fmt.Errorf("artifact must be a regular file: %s", real)
	}

	id, err := randomID()
	if err != nil {
		return Ticket{}, err
	}
	now := m.now().UTC()
	contentType := mime.TypeByExtension(filepath.Ext(real))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	t := Ticket{
		ID: id, Name: filepath.Base(real), SourcePath: real,
		Size: info.Size(), ModTime: info.ModTime().UTC(),
		ContentType:  contentType,
		DownloadPath: "/artifacts/" + id,
		ExpiresAt:    now.Add(m.ttl),
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.reapLocked(now)
	if len(m.tickets) >= m.maxActive {
		return Ticket{}, fmt.Errorf("too many active artifact tickets: limit=%d", m.maxActive)
	}
	m.tickets[id] = t
	return t, nil
}

func (m *Manager) Open(id string) (Ticket, *os.File, error) {
	now := m.now().UTC()

	m.mu.Lock()
	t, ok := m.tickets[id]
	if !ok {
		m.mu.Unlock()
		return Ticket{}, nil, ErrNotFound
	}
	if !now.Before(t.ExpiresAt) {
		delete(m.tickets, id)
		m.mu.Unlock()
		return Ticket{}, nil, ErrExpired
	}
	m.mu.Unlock()

	real, err := m.policy.ResolveExisting(t.SourcePath)
	if err != nil {
		return Ticket{}, nil, err
	}
	if real != t.SourcePath {
		return Ticket{}, nil, ErrChanged
	}
	f, err := os.Open(real)
	if err != nil {
		return Ticket{}, nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return Ticket{}, nil, err
	}
	if !info.Mode().IsRegular() ||
		info.Size() != t.Size ||
		!info.ModTime().UTC().Equal(t.ModTime) {
		_ = f.Close()
		return Ticket{}, nil, ErrChanged
	}
	return t, f, nil
}

func (m *Manager) ReapExpired() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	before := len(m.tickets)
	m.reapLocked(m.now().UTC())
	return before - len(m.tickets)
}

func (m *Manager) Active() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reapLocked(m.now().UTC())
	return len(m.tickets)
}

func (m *Manager) reapLocked(now time.Time) {
	for id, t := range m.tickets {
		if !now.Before(t.ExpiresAt) {
			delete(m.tickets, id)
		}
	}
}

func randomID() (string, error) {
	var raw [24]byte
	if _, err := io.ReadFull(rand.Reader, raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}
