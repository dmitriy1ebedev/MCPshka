package projectlease

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"mcpshka/internal/agents"
	"mcpshka/internal/systeminfo"
)

// A holder that died with its token (a chat or agent session that ended)
// leaves a lease nobody can release; work on that worktree stops for good
// (BUG-20261020-20: Codex blocked by codex-roadmap-0.1.156). A stale release
// proves the holder is gone — no heartbeat for StaleLeaseAge, no live owner
// process, no process using the worktree — pins the exact record, and the
// owner's Face ID authorises releasing it. It never transfers the lease.

// StaleLeaseAge is how long a lease must go without a heartbeat.
const StaleLeaseAge = 2 * time.Hour

// A heartbeat from before the host booted belongs to a holder the reboot
// killed, unless the holder is a remote chat that outlived it; such a chat
// heartbeats again soon after the host is back. So a lease whose last
// heartbeat predates boot is stale once RebootGrace has passed since boot.
const RebootGrace = 20 * time.Minute

// hostBootTime is swapped by tests; zero means unknown.
var hostBootTime = systeminfo.BootTime

// staleSince returns how long the holder has been silent by the rule that
// applies and the threshold it must reach.
func staleSince(last, now time.Time) (time.Duration, time.Duration) {
	if boot := hostBootTime(); !boot.IsZero() && last.Before(boot) {
		return now.Sub(boot), RebootGrace
	}
	return now.Sub(last), StaleLeaseAge
}

// endedAgentHolder proves the holder was an agent_task that has ended: its
// record covers the lease and its unit is no longer active. Swapped by tests.
var endedAgentHolder = func(root string, acquired, last time.Time) bool {
	t, ok := agents.EndedTaskCovering(root, acquired, last)
	if !ok {
		return false
	}
	return exec.Command("/usr/bin/systemctl", "is-active", "--quiet", "mcpshka-agent-task-"+t.ID+".service").Run() != nil
}

type StaleReleasePlan struct {
	Path          string    `json:"path"`
	LeaseID       string    `json:"lease_id"`
	Owner         string    `json:"owner"`
	ExecutionID   string    `json:"execution_id,omitempty"`
	RecordSHA256  string    `json:"record_sha256"`
	LastHeartbeat time.Time `json:"last_heartbeat"`
}

// staleReleasePath preserves the exact lease scope even after a worktree is
// removed; resolving Git here could select its parent's unrelated lease.
func (s *Service) staleReleasePath(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > 4096 || len(strings.Split(path, "/")) > 32 {
		return errors.New("noncanonical or over-budget stale lease scope: HOLD")
	}
	// Inspect every existing prefix, including ancestors of the allowed root.
	// A dangling symlink must never be mistaken for an absent directory.
	prefix := "/"
	existing := "/"
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		prefix = filepath.Join(prefix, part)
		info, err := os.Lstat(prefix)
		if os.IsNotExist(err) {
			break
		}
		if err != nil {
			return fmt.Errorf("stale lease directory unavailable: %w", err)
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return errors.New("stale lease scope contains an alias or nondirectory: HOLD")
		}
		existing = prefix
	}
	real, err := s.policy.ResolveExisting(existing)
	if err != nil || real != existing {
		return errors.New("stale lease scope is aliased or outside allowed roots: HOLD")
	}
	return nil
}

func (s *Service) staleEvidence(path string, now time.Time) (StaleReleasePlan, []byte, error) {
	if os.Geteuid() != 0 || s == nil || s.database == nil || s.stateErr != nil {
		return StaleReleasePlan{}, nil, errors.New("trusted root SQLite operator required")
	}
	root := path
	if err := s.staleReleasePath(path); err != nil {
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
	if r.ProjectRoot != root || r.Owner == "" || r.Token == "" || r.AcquiredAt.IsZero() {
		return StaleReleasePlan{}, nil, errors.New("lease record does not own the exact scope: HOLD")
	}
	last := r.AcquiredAt
	if r.HeartbeatAt.After(last) {
		last = r.HeartbeatAt
	}
	if silent, limit := staleSince(last, now); silent < limit && !endedAgentHolder(root, r.AcquiredAt, last) {
		if limit == RebootGrace {
			return StaleReleasePlan{}, nil, fmt.Errorf("last heartbeat predates the host reboot; %s since boot, under %s: a remote holder may still return: HOLD", silent.Round(time.Minute), RebootGrace)
		}
		return StaleReleasePlan{}, nil, fmt.Errorf("lease heartbeat is %s old, under %s: holder may be alive: HOLD", silent.Round(time.Minute), StaleLeaseAge)
	}
	if r.OwnerPID > 0 {
		if _, err := os.Stat("/proc/" + strconv.Itoa(r.OwnerPID)); !os.IsNotExist(err) {
			return StaleReleasePlan{}, nil, errors.New("bound owner process still exists: HOLD")
		}
	}
	holders, err := processHolders([]string{root, root + " (deleted)"}, false)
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
	if live != p {
		return ReleaseResult{}, errors.New("lease changed since preview: HOLD")
	}
	fence, err := s.lockInteractiveFence(p.Path)
	if err != nil {
		return ReleaseResult{}, err
	}
	defer fence.Close()
	if err := s.staleReleasePath(p.Path); err != nil {
		return ReleaseResult{}, err
	}
	ok, err := s.database.Delete("leases/"+filepath.Base(s.leasePath(p.Path)), raw)
	if err != nil || !ok {
		return ReleaseResult{}, errors.New("lease changed during release: HOLD")
	}
	return ReleaseResult{ProjectRoot: p.Path, Released: true}, nil
}
