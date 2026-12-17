package projectlease

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	ReasonCode   string    `json:"reason_code"`
}

type OwnerStaleReleaseResult struct {
	ReleaseResult
	Revocation ForcedRevocation `json:"revocation"`
}

const revocationPrefix = "project-lease-revocations/v1/"

func revocationKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return revocationPrefix + hex.EncodeToString(sum[:])
}

// ForceResetPlan pins the authority observed before the owner requests a reset.
type ForceResetPlan struct {
	Path         string `json:"path"`
	LeaseID      string `json:"lease_id"`
	Generation   uint64 `json:"generation"`
	GitCommonDir string `json:"git_common_dir,omitempty"`
}

// ForceRevoke accepts a live remote holder after an explicit decision by the
// owner. A stale reset instead re-proves the original preview's exact record.
func (s *Service) ForceRevoke(plan ForceResetPlan, by string, now time.Time) (ForcedRevocation, error) {
	return s.revokeByOwner(plan, nil, by, now)
}

func (s *Service) RevokeStaleByOwner(plan StaleReleasePlan, by string, now time.Time) (ForcedRevocation, error) {
	return s.revokeByOwner(ForceResetPlan{Path: plan.Path, LeaseID: plan.LeaseID, Generation: plan.Generation, GitCommonDir: plan.GitCommonDir}, &plan, by, now)
}

func (s *Service) revokeByOwner(plan ForceResetPlan, stale *StaleReleasePlan, by string, now time.Time) (ForcedRevocation, error) {
	path := plan.Path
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
	var raw []byte
	var err error
	if stale != nil {
		var live StaleReleasePlan
		live, raw, err = s.staleEvidence(path, now)
		if err == nil && live != *stale {
			return ForcedRevocation{}, recoveryRefusal("STALE_RECOVERY_PLAN", path, "lease changed since preview; request a fresh preview", nil)
		}
	} else {
		raw, err = s.database.Get(key)
	}

	if err != nil {
		return ForcedRevocation{}, recoveryRefusal("LEASE_REVOKE_RECORD_UNAVAILABLE", path, "could not read lease to revoke", err)
	}
	var r record
	if err := json.Unmarshal(raw, &r); err != nil || r.ProjectRoot != path || r.Token == "" {
		return ForcedRevocation{}, errors.New("lease record does not own the exact scope: HOLD")
	}
	if leaseIdentity(r) != plan.LeaseID || r.Generation != plan.Generation || r.CommonGitDir != plan.GitCommonDir {
		return ForcedRevocation{}, recoveryRefusal("LEASE_REVOKE_IDENTITY_CHANGED", path, "lease identity changed; observe current holder", nil)
	}
	if stale == nil {
		if err := s.recoveryQuiescent(path); err != nil {
			return ForcedRevocation{}, recoveryRefusal("LEASE_REVOKE_WRITERS_UNVERIFIED", path, "project writer status is unverified", err)
		}
		holders, err := recoveryProcessHolders(path)
		if err != nil || len(holders) != 0 {
			return ForcedRevocation{}, recoveryRefusal("LEASE_REVOKE_LOCAL_WRITERS", path, "local writers are active or unobservable", err)
		}
	}
	fence, err := s.lockInteractiveFence(path)
	if err != nil {
		return ForcedRevocation{}, recoveryRefusal("LEASE_REVOKE_FENCE_UNAVAILABLE", path, "lease fence could not be acquired", err)
	}
	defer fence.Close()
	current, err := s.database.Get(key)
	if err != nil || (string(current) != string(raw) && (stale != nil || !sameLeaseExceptHeartbeat(current, r))) {
		return ForcedRevocation{}, recoveryRefusal("LEASE_REVOKE_IDENTITY_CHANGED", path, "lease changed before rescue; observe current holder", nil)
	}
	raw = current
	out := ForcedRevocation{Path: path, LeaseID: plan.LeaseID, Owner: r.Owner, Generation: r.Generation, RevokedBy: by, RevokedAt: now.UTC(), ReasonCode: "LEASE_REVOKED_BY_OWNER"}
	if _, err := os.Stat(path); err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		commit, err := rescueCommit(ctx, path, plan.GitCommonDir, out.LeaseID)
		if err != nil {
			return ForcedRevocation{}, fmt.Errorf("rescue of uncommitted work failed, lease kept: %w", err)
		}
		if commit != "" {
			out.RescueBranch, out.RescueCommit = "rescue/"+out.LeaseID, commit
		}
	} else if !os.IsNotExist(err) {
		return ForcedRevocation{}, err
	}
	receipt, err := json.Marshal(out)
	if err != nil {
		return ForcedRevocation{}, err
	}
	if stale == nil {
		raw, err = s.database.Get(key)
		if err != nil || !sameLeaseExceptHeartbeat(raw, r) {
			return ForcedRevocation{}, errors.New("lease changed during rescue: observe the current holder")
		}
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

func sameLeaseExceptHeartbeat(raw []byte, expected record) bool {
	var live record
	if err := json.Unmarshal(raw, &live); err != nil {
		return false
	}
	live.HeartbeatAt = expected.HeartbeatAt
	return live == expected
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
		msg += "; uncommitted work is saved in branch " + r.RescueBranch + " (" + r.RescueCommit + ")"
	}
	return msg + "; acquire a new lease before continuing"
}

// rescueCommit snapshots the worktree into refs/heads/rescue/<id> through a
// private index, as the worktree owner (root-owned objects would break the
// repository for its user). Empty when nothing differs from HEAD.
func rescueCommit(ctx context.Context, path, commonDir, id string) (string, error) {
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
	top, err := git(nil, "rev-parse", "--show-toplevel")
	if err != nil || top != path {
		return "", fmt.Errorf("exact worktree is unavailable (%q, %v): HOLD", top, err)
	}
	liveCommonDir, err := git(nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil || liveCommonDir != commonDir {
		return "", errors.New("Git common directory changed or is unavailable: HOLD")
	}
	if err := rejectRecoveryGitExecutables(ctx, path); err != nil {
		return "", err
	}
	gitDir, err := git(nil, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	if gitDir != commonDir && filepath.Dir(gitDir) != filepath.Join(commonDir, "worktrees") {
		return "", errors.New("Git worktree metadata is outside the expected common directory: HOLD")
	}
	if resolved, err := filepath.EvalSymlinks(gitDir); err != nil || resolved != gitDir {
		return "", errors.New("Git worktree metadata path is unverified: HOLD")
	}
	dir, err := os.MkdirTemp(gitDir, "mcpshka-rescue-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	if owner != nil && owner.Uid != 0 {
		if err := os.Chown(dir, int(owner.Uid), int(owner.Gid)); err != nil {
			return "", err
		}
	}
	indexPath := filepath.Join(dir, "index")
	index := []string{"GIT_INDEX_FILE=" + indexPath}
	if err := copyRescueIndex(filepath.Join(gitDir, "index"), indexPath, owner); os.IsNotExist(err) {
		if _, err := git(index, "read-tree", "HEAD"); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	}
	head, err := git(nil, "rev-parse", "HEAD^{tree}")
	if err != nil {
		return "", err
	}
	staged, err := git(index, "write-tree")
	if err != nil {
		return "", err
	}
	if _, err := git(index, "add", "-A"); err != nil {
		return "", err
	}
	tree, err := git(index, "write-tree")
	if err != nil || (head == staged && head == tree) {
		return "", err
	}
	who := []string{"GIT_AUTHOR_NAME=mcpshka", "GIT_AUTHOR_EMAIL=mcpshka@localhost", "GIT_COMMITTER_NAME=mcpshka", "GIT_COMMITTER_EMAIL=mcpshka@localhost"}
	ref := "refs/heads/rescue/" + id
	previous, err := git(nil, "for-each-ref", "--format=%(objectname)", ref)
	if err != nil {
		return "", err
	}
	parents := []string{"-p", "HEAD"}
	expected := previous
	if previous == "" {
		expected = strings.Repeat("0", len(head))
	} else {
		parents = append(parents, "-p", previous)
	}
	var commit string
	if staged != head {
		args := append([]string{"commit-tree", staged}, parents...)
		commit, err = git(who, append(args, "-m", "rescue: staged work of lease "+id)...)
		if err != nil {
			return "", err
		}
		parents = []string{"-p", commit}
	}
	if tree != staged {
		args := append([]string{"commit-tree", tree}, parents...)
		commit, err = git(who, append(args, "-m", "rescue: worktree of lease "+id)...)
		if err != nil {
			return "", err
		}
	}
	if _, err := git(nil, "update-ref", ref, commit, expected); err != nil {
		return "", err
	}
	return commit, nil
}

func copyRescueIndex(src, dst string, owner *syscall.Stat_t) error {
	in, err := os.OpenFile(src, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	st, err := in.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return errors.New("Git index is not a regular file: HOLD")
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer out.Close()
	if owner != nil && owner.Uid != 0 {
		if err := out.Chown(int(owner.Uid), int(owner.Gid)); err != nil {
			return err
		}
	}
	_, err = io.Copy(out, in)
	return err
}
