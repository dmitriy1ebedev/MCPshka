package projectlease

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ForcedRevocation is the receipt of the owner's forced «сбрось блокировку»
// (R2): the holder may still be alive, the owner decided. It never carries
// the holder's token; the previous holder finds it by the token's hash.
type ForcedRevocation struct {
	Path         string    `json:"path"`
	LeaseID      string    `json:"lease_id"`
	Owner        string    `json:"owner"`
	Generation   uint64    `json:"generation"`
	RescueBranch string    `json:"rescue_branch,omitempty"`
	RescueCommit string    `json:"rescue_commit,omitempty"`
	RevokedBy    string    `json:"revoked_by"`
	RevokedAt    time.Time `json:"revoked_at"`
}

const revocationPrefix = "project-lease-revocations/v1/"

func revocationKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return revocationPrefix + hex.EncodeToString(sum[:])
}

// ForceRevoke frees a lease against a live holder: uncommitted work (tracked
// and untracked) first goes to branch rescue/<lease> without touching the
// worktree, then the exact record is deleted by CAS with the receipt, so the
// old holder's next call answers LEASE_REVOKED_BY_OWNER instead of a
// generic stale receipt.
func (s *Service) ForceRevoke(path, by string, now time.Time) (ForcedRevocation, error) {
	if s == nil || s.database == nil || s.stateErr != nil || os.Geteuid() != 0 {
		return ForcedRevocation{}, errors.New("trusted root SQLite operator required")
	}
	if by == "" {
		return ForcedRevocation{}, errors.New("revoking owner required")
	}
	s.interactiveMu.Lock()
	defer s.interactiveMu.Unlock()
	if err := s.staleReleasePath(path); err != nil {
		return ForcedRevocation{}, err
	}
	key := "leases/" + filepath.Base(s.leasePath(path))
	raw, err := s.database.Get(key)
	if err != nil {
		return ForcedRevocation{}, fmt.Errorf("no lease to revoke: %w", err)
	}
	var r record
	if err := json.Unmarshal(raw, &r); err != nil || r.ProjectRoot != path || r.Token == "" {
		return ForcedRevocation{}, errors.New("lease record does not own the exact scope: HOLD")
	}
	fence, err := s.lockInteractiveFence(path)
	if err != nil {
		return ForcedRevocation{}, err
	}
	defer fence.Close()
	out := ForcedRevocation{Path: path, LeaseID: leaseIdentity(r), Owner: r.Owner, Generation: r.Generation, RevokedBy: by, RevokedAt: now.UTC()}
	if _, err := os.Stat(path); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		commit, err := rescueCommit(ctx, path, out.LeaseID)
		if err != nil {
			return ForcedRevocation{}, fmt.Errorf("rescue of uncommitted work failed, lease kept: %w", err)
		}
		if commit != "" {
			out.RescueBranch, out.RescueCommit = "rescue/"+out.LeaseID, commit
		}
	}
	receipt, err := json.Marshal(out)
	if err != nil {
		return ForcedRevocation{}, err
	}
	ok, err := s.database.DeleteWithJournal(key, raw, revocationKey(r.Token), receipt)
	if err != nil {
		return ForcedRevocation{}, fmt.Errorf("forced revocation outcome UNKNOWN; check lease status: %w", err)
	}
	if !ok {
		return ForcedRevocation{}, errors.New("lease changed during revocation: repeat")
	}
	return out, nil
}

// Revoked returns the owner's revocation of the lease this token held.
func (s *Service) Revoked(token string) (ForcedRevocation, bool) {
	if s == nil || s.database == nil || token == "" {
		return ForcedRevocation{}, false
	}
	raw, err := s.database.Get(revocationKey(token))
	var out ForcedRevocation
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return ForcedRevocation{}, false
	}
	return out, true
}

func (r ForcedRevocation) Error() string {
	msg := fmt.Sprintf("LEASE_REVOKED_BY_OWNER: %s lease %s was revoked by %s at %s", r.Path, r.LeaseID, r.RevokedBy, r.RevokedAt.Format(time.RFC3339))
	if r.RescueBranch != "" {
		msg += "; uncommitted work is saved in branch " + r.RescueBranch + " (" + r.RescueCommit[:12] + ")"
	}
	return msg + "; acquire a new lease before continuing"
}

// rescueCommit snapshots the worktree into refs/heads/rescue/<id> through a
// private index, as the worktree owner (root-owned objects would break the
// repository for its user). Empty when nothing differs from HEAD.
func rescueCommit(ctx context.Context, path, id string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	owner, _ := st.Sys().(*syscall.Stat_t)
	git := func(env []string, args ...string) (string, error) {
		c := retirementGitCommand(ctx, path, args...)
		c.Env = append(c.Env, env...)
		if owner != nil && owner.Uid != 0 {
			c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: owner.Uid, Gid: owner.Gid}}
		}
		out, err := c.Output()
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(exit.Stderr)))
			}
			return "", err
		}
		return strings.TrimSpace(string(out)), nil
	}
	gitDir, err := git(nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(gitDir, "mcpshka-rescue.index")}
	defer os.Remove(filepath.Join(gitDir, "mcpshka-rescue.index"))
	if _, err := git(index, "read-tree", "HEAD"); err != nil {
		return "", err
	}
	if _, err := git(index, "add", "-A"); err != nil {
		return "", err
	}
	tree, err := git(index, "write-tree")
	if err != nil {
		return "", err
	}
	head, err := git(nil, "rev-parse", "HEAD^{tree}")
	if err != nil || tree == head {
		return "", err
	}
	who := []string{"GIT_AUTHOR_NAME=mcpshka", "GIT_AUTHOR_EMAIL=mcpshka@localhost", "GIT_COMMITTER_NAME=mcpshka", "GIT_COMMITTER_EMAIL=mcpshka@localhost"}
	commit, err := git(who, "commit-tree", tree, "-p", "HEAD", "-m", "rescue: uncommitted work of lease "+id+" before the owner's forced reset")
	if err != nil {
		return "", err
	}
	if _, err := git(nil, "update-ref", "refs/heads/rescue/"+id, commit); err != nil {
		return "", err
	}
	return commit, nil
}
