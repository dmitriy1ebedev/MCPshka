package projectlease

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// A holder that died with its token (a chat or agent session that ended)
// leaves a lease nobody can release; work on that worktree stops for good
// (BUG-20261020-20: Codex blocked by codex-roadmap-0.1.156). A stale release
// proves the holder is gone — no heartbeat for StaleLeaseAge, no live owner
// process, no process using the worktree — pins the exact record, and the
// owner's Face ID authorises releasing it. It never transfers the lease.

// StaleLeaseAge is how long a lease must go without a heartbeat.
const StaleLeaseAge = 2 * time.Hour

type StaleReleasePlan struct {
	Path          string    `json:"path"`
	LeaseID       string    `json:"lease_id"`
	Owner         string    `json:"owner"`
	ExecutionID   string    `json:"execution_id,omitempty"`
	RecordSHA256  string    `json:"record_sha256"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
}

func (s *Service) staleEvidence(path string, now time.Time) (StaleReleasePlan, []byte, error) {
	if os.Geteuid() != 0 || s == nil || s.database == nil || s.stateErr != nil {
		return StaleReleasePlan{}, nil, errors.New("trusted root SQLite operator required")
	}
	root, err := s.projectRoot(path)
	if err != nil {
		return StaleReleasePlan{}, nil, err
	}
	key := "leases/" + filepath.Base(s.leasePath(root))
	raw, err := s.database.Get(key)
	if err != nil {
		return StaleReleasePlan{}, nil, fmt.Errorf("no lease to release: %w", err)
	}
	var r record
	if err := json.Unmarshal(raw, &r); err != nil {
		return StaleReleasePlan{}, nil, err
	}
	last := r.AcquiredAt
	if r.HeartbeatAt.After(last) {
		last = r.HeartbeatAt
	}
	if now.Sub(last) < StaleLeaseAge {
		return StaleReleasePlan{}, nil, fmt.Errorf("lease heartbeat is %s old, under %s: holder may be alive: HOLD", now.Sub(last).Round(time.Minute), StaleLeaseAge)
	}
	if r.OwnerPID > 0 {
		if _, err := os.Stat("/proc/" + strconv.Itoa(r.OwnerPID)); err == nil {
			return StaleReleasePlan{}, nil, errors.New("bound owner process still exists: HOLD")
		}
	}
	holders, err := sealedProcessHolders([]string{root})
	if err != nil {
		return StaleReleasePlan{}, nil, errors.New("incomplete process evidence: HOLD")
	}
	if len(holders) > 0 {
		return StaleReleasePlan{}, nil, errors.New("live processes use the worktree: HOLD; " + summarizeHolders(holders))
	}
	sum := sha256.Sum256(raw)
	return StaleReleasePlan{Path: root, LeaseID: leaseIdentity(r), Owner: r.Owner, ExecutionID: r.ExecutionID, RecordSHA256: hex.EncodeToString(sum[:]), LastHeartbeat: last}, raw, nil
}

// PreviewStaleRelease returns the pinned plan when the holder is provably gone.
func (s *Service) PreviewStaleRelease(path string, now time.Time) (StaleReleasePlan, error) {
	p, _, err := s.staleEvidence(path, now)
	return p, err
}

// ReleaseStale re-proves the evidence and deletes exactly the pinned record.
func (s *Service) ReleaseStale(p StaleReleasePlan, now time.Time) (ReleaseResult, error) {
	s.interactiveMu.Lock()
	defer s.interactiveMu.Unlock()
	// Prove first (the fence lock is itself an open file), then take the fence
	// and delete by CAS on exactly the proven bytes: any acquire, heartbeat or
	// transfer in between changes the record and the delete fails.
	live, raw, err := s.staleEvidence(p.Path, now)
	if err != nil {
		return ReleaseResult{}, err
	}
	if live.RecordSHA256 != p.RecordSHA256 || live.LeaseID != p.LeaseID || live.Owner != p.Owner {
		return ReleaseResult{}, errors.New("lease changed since preview: HOLD")
	}
	fence, err := s.lockInteractiveFence(p.Path)
	if err != nil {
		return ReleaseResult{}, err
	}
	defer fence.Close()
	ok, err := s.database.Delete("leases/"+filepath.Base(s.leasePath(p.Path)), raw)
	if err != nil || !ok {
		return ReleaseResult{}, errors.New("lease changed during release: HOLD")
	}
	return ReleaseResult{ProjectRoot: p.Path, Released: true}, nil
}
