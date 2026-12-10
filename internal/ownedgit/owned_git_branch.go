package ownedgit

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/failure"
	"mcpshka/internal/gitobjects"
	"mcpshka/internal/integrationqueue"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/repopath"
)

// OwnedGitBranch records an actual root-issued branch birth, not ownership
// inferred from a branch name, queue owner, or a pre-existing checkout.
type OwnedGitBranch struct {
	Version    int                           `json:"version"`
	ID         string                        `json:"id"`
	Repository repopath.DirectoryIdentity    `json:"repository"`
	Ref        string                        `json:"ref"`
	Commit     string                        `json:"commit"`
	Owner      candidateimage.CandidateOwner `json:"owner"`
	State      string                        `json:"state"`
	Device     uint64                        `json:"device"`
	Inode      uint64                        `json:"inode"`
}

func ownedGitBranchKey(id string) string { return "executor/owned-git-branches/" + id + ".json" }

func ownedGitBranchNameKey(repo, ref string) string {
	sum := sha256.Sum256([]byte(repo + "\x00" + ref))
	return "executor/owned-git-branch-names/" + hex.EncodeToString(sum[:]) + ".json"
}

// PrepareBranch requires the caller to hold the repository lock before the permit lock.
func (s Store) PrepareBranch(ctx context.Context, id string, repo repopath.DirectoryIdentity, branch string, owner candidateimage.CandidateOwner, afterPublish func() error) (OwnedGitBranch, error) {
	if !integrationqueue.ValidSourceBranch(branch) {
		return OwnedGitBranch{}, failure.ErrHold
	}
	return s.prepareOwnedGitRef(ctx, id, repo, "refs/heads/"+branch, owner, afterPublish)
}

func validOwnedGitRef(ref string) bool {
	return (strings.HasPrefix(ref, "refs/heads/") && integrationqueue.ValidSourceBranch(strings.TrimPrefix(ref, "refs/heads/"))) ||
		(strings.HasPrefix(ref, "refs/mcpshka/recovery/owned-branches/") && permitrecord.ValidID(strings.TrimPrefix(ref, "refs/mcpshka/recovery/owned-branches/")))
}

// Recovery refs use the same inode-before-publication journal. They cannot
// match an integration source branch and therefore cannot acquire cleanup authority.
func (s Store) prepareOwnedGitRef(ctx context.Context, id string, repo repopath.DirectoryIdentity, ref string, owner candidateimage.CandidateOwner, afterPublish func() error) (OwnedGitBranch, error) {
	if ctx.Err() != nil {
		return OwnedGitBranch{}, ctx.Err()
	}
	if s.DB == nil || !permitrecord.ValidID(id) || !validOwnedGitRef(ref) {
		return OwnedGitBranch{}, failure.ErrHold
	}
	if err := s.VerifyRepository(ctx, repo); err != nil {
		return OwnedGitBranch{}, failure.ErrHold
	}
	if err := s.VerifyOwner(ctx, owner); err != nil {
		return OwnedGitBranch{}, failure.ErrHold
	}
	root, err := os.OpenRoot(repo.CommonDir)
	if err != nil {
		return OwnedGitBranch{}, failure.ErrHold
	}
	defer root.Close()
	if err := gitobjects.Validate(ctx, root, owner.PermitCommit); err != nil {
		return OwnedGitBranch{}, failure.ErrHold
	}
	want := OwnedGitBranch{Version: 1, ID: id, Repository: repo, Ref: ref, Commit: owner.PermitCommit, Owner: owner, State: "CREATE_INTENT"}
	// A lost birth must reserve the name even before the ref exists.
	reservationKey := ownedGitBranchNameKey(repo.CommonDir, want.Ref)
	reservation, _ := json.Marshal(want)
	reserved, err := s.DB.PutIfAbsent(reservationKey, reservation)
	if err != nil {
		return want, err
	}
	if !reserved {
		prior, err := s.DB.GetContext(ctx, reservationKey)
		if err != nil || !bytes.Equal(prior, reservation) {
			return want, failure.ErrHold
		}
	}
	raw, err := s.DB.GetContext(ctx, ownedGitBranchKey(id))
	born := want
	if os.IsNotExist(err) {
		if _, e := root.Lstat(want.Ref); !os.IsNotExist(e) {
			return born, failure.ErrHold
		}
		raw, _ = json.Marshal(want)
		fresh, e := s.DB.PutIfAbsent(ownedGitBranchKey(id), raw)
		if e != nil {
			return born, e
		}
		if !fresh {
			return born, failure.ErrHold
		}
	} else {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err != nil || len(raw) > 8192 || d.Decode(&born) != nil || d.Decode(new(any)) != io.EOF {
			return born, failure.ErrHold
		}
		pins := born
		pins.State = want.State
		pins.Device = 0
		pins.Inode = 0
		if pins != want {
			return born, failure.ErrHold
		}
	}
	if born.State == "READY" {
		return born, inspectOwnedGitBranch(root, born, born.Ref, s.UID)
	}
	dir := filepath.Dir(born.Ref)
	tmp := filepath.Join(dir, ".birth-"+id)
	if born.State == "CREATE_INTENT" {
		if born.Device != 0 || born.Inode != 0 {
			return born, failure.ErrHold
		}
		if _, e := root.Lstat(born.Ref); !os.IsNotExist(e) {
			return born, failure.ErrHold
		}
		if err := root.MkdirAll(dir, 0700); err != nil {
			return born, failure.ErrHold
		}
		// Persist every directory edge, not only the final ref directory.
		for at := dir; ; at = filepath.Dir(at) {
			d, err := root.Open(at)
			if err != nil {
				return born, failure.ErrHold
			}
			se := d.Sync()
			ce := d.Close()
			if se != nil || ce != nil {
				return born, failure.ErrHold
			}
			if at == "." {
				break
			}
		}
		f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
		if e != nil {
			return born, failure.ErrHold
		}
		_, we := io.WriteString(f, born.Commit+"\n")
		se := f.Sync()
		info, ie := f.Stat()
		ce := f.Close()
		if we != nil || se != nil || ie != nil || ce != nil {
			return born, failure.ErrHold
		}
		if err := s.SyncRef(root, tmp); err != nil {
			return born, failure.ErrHold
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != s.UID || st.Nlink != 1 || uint64(st.Dev) != repo.Device {
			return born, failure.ErrHold
		}
		born.State = "CREATED"
		born.Device = uint64(st.Dev)
		born.Inode = st.Ino
		next, _ := json.Marshal(born)
		ok, e = s.DB.Replace(ownedGitBranchKey(id), raw, next)
		if e != nil || !ok {
			return born, failure.ErrHold
		}
		raw = next
	}
	if born.State != "CREATED" || born.Device != repo.Device || born.Inode == 0 {
		return born, failure.ErrHold
	}
	if _, e := root.Lstat(born.Ref); os.IsNotExist(e) {
		if err := inspectOwnedGitBranch(root, born, tmp, s.UID); err != nil {
			return born, err
		}
		d, e := root.Open(dir)
		if e != nil {
			return born, failure.ErrHold
		}
		e = unix.Renameat2(int(d.Fd()), filepath.Base(tmp), int(d.Fd()), filepath.Base(born.Ref), unix.RENAME_NOREPLACE)
		se := d.Sync()
		ce := d.Close()
		if e != nil || se != nil || ce != nil {
			return born, failure.ErrHold
		}
	} else if e != nil {
		return born, failure.ErrHold
	}
	if err := inspectOwnedGitBranch(root, born, born.Ref, s.UID); err != nil {
		return born, err
	}
	if _, e := root.Lstat(tmp); !os.IsNotExist(e) {
		return born, failure.ErrHold
	}
	if afterPublish != nil {
		if err := afterPublish(); err != nil {
			return born, err
		}
	}
	if err := s.SyncRef(root, born.Ref); err != nil {
		return born, failure.ErrHold
	}
	born.State = "READY"
	next, _ := json.Marshal(born)
	ok, err := s.DB.Replace(ownedGitBranchKey(id), raw, next)
	if err != nil || !ok {
		return born, failure.ErrHold
	}
	return born, nil
}

func inspectOwnedGitBranch(root *os.Root, born OwnedGitBranch, path string, uid uint32) error {
	f, err := root.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return failure.ErrHold
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 41 {
		return failure.ErrHold
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uid || st.Nlink != 1 || uint64(st.Dev) != born.Device || st.Ino != born.Inode {
		return failure.ErrHold
	}
	raw, err := io.ReadAll(io.LimitReader(f, 42))
	if err != nil || string(raw) != born.Commit+"\n" {
		return failure.ErrHold
	}
	public, err := root.Lstat(path)
	if err != nil || !os.SameFile(info, public) {
		return failure.ErrHold
	}
	return nil
}
