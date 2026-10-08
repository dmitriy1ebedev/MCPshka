package projectlease

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/gitops"
	"mcpshka/internal/policy"
	"mcpshka/internal/statestore"
)

type Service struct {
	dir      string
	policy   *policy.Policy
	git      *gitops.Service
	database *statestore.DB
	stateErr error
}

// A lease never expires automatically. A heartbeat is evidence of owner
// activity, not permission for another writer to take over.
const leaseReviewAfter = 30 * time.Minute

type record struct {
	ProjectRoot string    `json:"project_root"`
	Owner       string    `json:"owner"`
	Token       string    `json:"token"`
	AcquiredAt  time.Time `json:"acquired_at"`
	HeartbeatAt time.Time `json:"heartbeat_at,omitempty"`
}

type Status struct {
	Held                   bool       `json:"held"`
	ProjectRoot            string     `json:"project_root"`
	Owner                  string     `json:"owner,omitempty"`
	AcquiredAt             time.Time  `json:"acquired_at,omitempty"`
	LastHeartbeatAt        *time.Time `json:"last_heartbeat_at,omitempty"`
	AgeSeconds             int64      `json:"age_seconds,omitempty"`
	ReconciliationRequired bool       `json:"reconciliation_required"`
	OwnerLiveness          string     `json:"owner_liveness,omitempty"`
	Reclaimable            bool       `json:"reclaimable"`
}

type AcquireResult struct {
	Status Status `json:"status"`
	Token  string `json:"token"`
}

type ReleaseResult struct {
	ProjectRoot string `json:"project_root"`
	Released    bool   `json:"released"`
}

type HeartbeatResult struct {
	Status Status `json:"status"`
}

func New(dir string, p *policy.Policy) *Service {
	if p == nil {
		p = policy.Default()
	}
	db, err := statestore.Active(filepath.Dir(dir))
	return &Service{dir: dir, policy: p, git: gitops.New(p), database: db, stateErr: err}
}

func (s *Service) Acquire(path, owner string) (AcquireResult, error) {
	if s.stateErr != nil {
		return AcquireResult{}, s.stateErr
	}
	owner = strings.TrimSpace(owner)
	if owner == "" {
		return AcquireResult{}, errors.New("lease owner is required")
	}
	root, err := s.projectRoot(path)
	if err != nil {
		return AcquireResult{}, err
	}
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return AcquireResult{}, fmt.Errorf("create lease directory: %w", err)
	}
	token, err := randomToken()
	if err != nil {
		return AcquireResult{}, err
	}
	r := record{
		ProjectRoot: root,
		Owner:       owner,
		Token:       token,
		AcquiredAt:  time.Now().UTC(),
	}
	data, err := json.Marshal(r)
	if err != nil {
		return AcquireResult{}, err
	}
	data = append(data, '\n')
	if s.database != nil {
		ok, err := s.database.PutIfAbsent("leases/"+filepath.Base(s.leasePath(root)), data)
		if err != nil {
			return AcquireResult{}, err
		}
		if !ok {
			return AcquireResult{}, errors.New("project lease already held")
		}
		return AcquireResult{Status: publicStatus(r), Token: token}, nil
	}

	tmp, err := os.CreateTemp(s.dir, ".lease-")
	if err != nil {
		return AcquireResult{}, err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return AcquireResult{}, err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return AcquireResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return AcquireResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return AcquireResult{}, err
	}

	final := s.leasePath(root)
	if err := os.Link(tmpName, final); err != nil {
		if os.IsExist(err) {
			held, readErr := s.readRecord(final)
			if readErr != nil {
				return AcquireResult{}, fmt.Errorf("project lease already exists and cannot be read: %w", readErr)
			}
			return AcquireResult{}, fmt.Errorf("project lease held by %q since %s", held.Owner, held.AcquiredAt.Format(time.RFC3339))
		}
		return AcquireResult{}, fmt.Errorf("acquire project lease: %w", err)
	}
	_ = syncDir(s.dir)
	return AcquireResult{
		Status: publicStatus(r),
		Token:  token,
	}, nil
}

// Heartbeat renews evidence only for the current token holder. It never
// reclaims an old lease, and a concurrent release cannot be resurrected.
func (s *Service) Heartbeat(path, token string) (HeartbeatResult, error) {
	if s.stateErr != nil {
		return HeartbeatResult{}, s.stateErr
	}
	if token == "" {
		return HeartbeatResult{}, errors.New("lease token is required")
	}
	// Legacy file records have no cross-process compare-and-swap operation.
	if s.database == nil {
		return HeartbeatResult{}, errors.New("lease heartbeat requires SQLite CAS")
	}
	root, err := s.projectRoot(path)
	if err != nil {
		return HeartbeatResult{}, err
	}
	key := "leases/" + filepath.Base(s.leasePath(root))
	data, err := s.database.Get(key)
	if err != nil {
		return HeartbeatResult{}, err
	}
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		return HeartbeatResult{}, fmt.Errorf("decode lease: %w", err)
	}
	if r.ProjectRoot != root || r.Owner == "" || r.AcquiredAt.IsZero() || r.Token == "" {
		return HeartbeatResult{}, errors.New("invalid lease record")
	}
	if len(token) != len(r.Token) || subtle.ConstantTimeCompare([]byte(token), []byte(r.Token)) != 1 {
		return HeartbeatResult{}, errors.New("lease token does not match current holder")
	}
	now := time.Now().UTC()
	if now.Before(r.AcquiredAt) || (!r.HeartbeatAt.IsZero() && now.Before(r.HeartbeatAt)) {
		return HeartbeatResult{}, errors.New("clock moved backwards; lease requires reconciliation")
	}
	r.HeartbeatAt = now
	updated, err := json.Marshal(r)
	if err != nil {
		return HeartbeatResult{}, err
	}
	updated = append(updated, '\n')
	ok, err := s.database.Replace(key, data, updated)
	if err != nil {
		return HeartbeatResult{}, err
	}
	if !ok {
		return HeartbeatResult{}, errors.New("lease changed during heartbeat")
	}
	return HeartbeatResult{Status: publicStatus(r)}, nil
}

func (s *Service) Status(path string) (Status, error) {
	root, err := s.projectRoot(path)
	if err != nil {
		return Status{}, err
	}
	r, err := s.readRecord(s.leasePath(root))
	if errors.Is(err, os.ErrNotExist) {
		return Status{Held: false, ProjectRoot: root}, nil
	}
	if err != nil {
		return Status{}, err
	}
	return publicStatus(r), nil
}

func (s *Service) Release(path, token string) (ReleaseResult, error) {
	if token == "" {
		return ReleaseResult{}, errors.New("lease token is required")
	}
	root, err := s.projectRoot(path)
	if err != nil {
		return ReleaseResult{}, err
	}
	final := s.leasePath(root)
	r, err := s.readRecord(final)
	if err != nil {
		return ReleaseResult{}, err
	}
	if len(token) != len(r.Token) || subtle.ConstantTimeCompare([]byte(token), []byte(r.Token)) != 1 {
		return ReleaseResult{}, errors.New("lease token does not match current holder")
	}
	if s.database != nil {
		data, err := s.database.Get("leases/" + filepath.Base(final))
		if err != nil {
			return ReleaseResult{}, err
		}
		var current record
		if err = json.Unmarshal(data, &current); err != nil {
			return ReleaseResult{}, err
		}
		if len(token) != len(current.Token) || subtle.ConstantTimeCompare([]byte(token), []byte(current.Token)) != 1 {
			return ReleaseResult{}, errors.New("lease token changed")
		}
		ok, err := s.database.Delete("leases/"+filepath.Base(final), data)
		if err != nil || !ok {
			return ReleaseResult{}, errors.New("lease changed during release")
		}
		return ReleaseResult{ProjectRoot: root, Released: true}, nil
	}
	if err := os.Remove(final); err != nil {
		return ReleaseResult{}, fmt.Errorf("release project lease: %w", err)
	}
	_ = syncDir(s.dir)
	return ReleaseResult{ProjectRoot: root, Released: true}, nil
}

func (s *Service) projectRoot(path string) (string, error) {
	real, err := s.policy.ResolveExisting(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	base := real
	if !info.IsDir() {
		base = filepath.Dir(real)
	}
	if root, err := s.git.RepoRoot(base); err == nil {
		return filepath.Clean(root), nil
	}
	return filepath.Clean(base), nil
}

func (s *Service) leasePath(root string) string {
	sum := sha256.Sum256([]byte(root))
	return filepath.Join(s.dir, hex.EncodeToString(sum[:16])+".json")
}

func (s *Service) readRecord(path string) (record, error) {
	if s.stateErr != nil {
		return record{}, s.stateErr
	}
	var data []byte
	var err error
	if s.database != nil {
		data, err = s.database.Get("leases/" + filepath.Base(path))
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return record{}, err
	}
	var r record
	if err := json.Unmarshal(data, &r); err != nil {
		return record{}, fmt.Errorf("decode lease: %w", err)
	}
	if r.ProjectRoot == "" || r.Owner == "" || r.Token == "" || r.AcquiredAt.IsZero() {
		return record{}, errors.New("invalid lease record")
	}
	return r, nil
}

func publicStatus(r record) Status {
	return publicStatusAt(r, time.Now().UTC())
}

func publicStatusAt(r record, now time.Time) Status {
	last := r.AcquiredAt
	var heartbeat *time.Time
	if !r.HeartbeatAt.IsZero() {
		t := r.HeartbeatAt
		heartbeat = &t
		if t.After(last) {
			last = t
		}
	}
	age := now.Sub(last)
	if age < 0 {
		age = 0
	}
	// This is an advisory signal only: age does not prove owner death.
	review := now.Sub(last) >= leaseReviewAfter || last.After(now.Add(5*time.Minute))
	return Status{
		Held:                   true,
		ProjectRoot:            r.ProjectRoot,
		Owner:                  r.Owner,
		AcquiredAt:             r.AcquiredAt,
		LastHeartbeatAt:        heartbeat,
		AgeSeconds:             int64(age / time.Second),
		ReconciliationRequired: review,
		OwnerLiveness:          "unverified",
		Reclaimable:            false,
	}
}

func randomToken() (string, error) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate lease token: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

func syncDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}
