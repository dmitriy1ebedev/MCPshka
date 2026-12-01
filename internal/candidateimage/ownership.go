package candidateimage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"syscall"
	"time"

	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/repopath"
)

type CandidateOwner struct {
	Pin                    permitrecord.Pin
	LaunchID, PermitCommit string
}

type CandidateOwnership struct {
	Version           int
	ID, State, SHA256 string
	Kind              string
	Size              int64
	Parent            repopath.DirectoryIdentity
	ParentMount       uint64
	Owner             CandidateOwner
	Artifact          ArtifactIdentity
}

func OwnershipKey(id string) string {
	return "executor/candidate-ownership/v1/" + id + ".json"
}

func inspectCandidateOwnership(ctx context.Context, root *os.Root, born CandidateOwnership, uid uint32) error {
	f, err := root.OpenFile(born.ID+".candidate", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return failure.ErrHold
	}
	defer f.Close()
	before, err := Artifact(f)
	if err != nil || before != born.Artifact || before.UID != uid || before.Mode != 0400 || before.Mount != born.ParentMount {
		return failure.ErrHold
	}
	hash, err := Hash(ctx, f, before.Size)
	if err != nil {
		return err
	}
	after, err := Artifact(f)
	if err != nil || after != before || hash != born.SHA256 {
		return failure.ErrHold
	}
	info, err := root.Lstat(born.ID + ".candidate")
	if err != nil || !info.Mode().IsRegular() {
		return failure.ErrHold
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Dev) != before.Device || st.Ino != before.Inode || st.Ctim.Sec*1e9+st.Ctim.Nsec != before.Ctime {
		return failure.ErrHold
	}
	return nil
}

// WithStoreLock serializes publication and retirement before either can lock a permit.
func WithStoreLock(ctx context.Context, parent string, uid uint32, fn func() error) error {
	identity, err := repopath.ProtectedDirectoryIdentity(parent, uid)
	if err != nil || fn == nil {
		return failure.ErrHold
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return failure.ErrHold
	}
	defer root.Close()
	parentInfo, err := root.Stat(".")
	if err != nil {
		return failure.ErrHold
	}
	parentStat, ok := parentInfo.Sys().(*syscall.Stat_t)
	if !ok || uint64(parentStat.Dev) != identity.Device || parentStat.Ino != identity.Inode {
		return failure.ErrHold
	}
	f, err := root.OpenFile(".store.lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return failure.ErrHold
	}
	defer f.Close()
	var st syscall.Stat_t
	if syscall.Fstat(int(f.Fd()), &st) != nil || st.Uid != uid || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Mode&07777 != 0600 || st.Nlink != 1 {
		return failure.ErrHold
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
			return failure.ErrHold
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	current, err := repopath.ProtectedDirectoryIdentity(parent, uid)
	info, statErr := root.Lstat(".store.lock")
	if err != nil || current != identity || statErr != nil {
		return failure.ErrHold
	}
	pathStat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || uint64(pathStat.Dev) != uint64(st.Dev) || pathStat.Ino != st.Ino {
		return failure.ErrHold
	}
	return fn()
}

// Publish takes the store lock before the owner's permit lock.
func (s Store) Publish(ctx context.Context, parent, id string, owner CandidateOwner, source *os.File, digest string, uid uint32, withPermitLock PermitLock) (CandidateOwnership, error) {
	if withPermitLock == nil {
		return CandidateOwnership{}, failure.ErrHold
	}
	var born CandidateOwnership
	err := WithStoreLock(ctx, parent, uid, func() error {
		return withPermitLock(ctx, owner.Pin, func() error {
			var err error
			born, err = s.PublishLocked(ctx, parent, id, owner, source, digest, uid)
			return err
		})
	})
	return born, err
}

// PublishLocked requires the store and permit locks.
func (s Store) PublishLocked(ctx context.Context, parent, id string, owner CandidateOwner, source *os.File, digest string, uid uint32) (CandidateOwnership, error) {
	if err := ctx.Err(); err != nil {
		return CandidateOwnership{}, err
	}
	if s.db == nil || s.checkSpace == nil || !permitrecord.ValidID(id) || !digestPattern.MatchString(digest) {
		return CandidateOwnership{}, failure.ErrHold
	}
	if err := s.checkOwner(ctx, owner); err != nil {
		return CandidateOwnership{}, err
	}
	parentIdentity, err := repopath.ProtectedDirectoryIdentity(parent, uid)
	if err != nil {
		return CandidateOwnership{}, err
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return CandidateOwnership{}, failure.ErrHold
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return CandidateOwnership{}, failure.ErrHold
	}
	defer dir.Close()
	parentMount, err := Mount(dir)
	if err != nil {
		return CandidateOwnership{}, err
	}
	pinned, err := dir.Stat()
	if err != nil {
		return CandidateOwnership{}, failure.ErrHold
	}
	pst, ok := pinned.Sys().(*syscall.Stat_t)
	if !ok || uint64(pst.Dev) != parentIdentity.Device || pst.Ino != parentIdentity.Inode {
		return CandidateOwnership{}, failure.ErrHold
	}
	intent := CandidateOwnership{Version: 1, ID: id, State: "CREATE_INTENT", Kind: "supervisor-copy-v1", SHA256: digest, Parent: parentIdentity, ParentMount: parentMount, Owner: owner}
	raw, err := s.db.GetContext(ctx, OwnershipKey(id))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return CandidateOwnership{}, err
	}
	var created CandidateOwnership
	if err == nil {
		if len(raw) > 4096 {
			return CandidateOwnership{}, failure.ErrHold
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if dec.Decode(&created) != nil || dec.Decode(new(any)) != io.EOF || created.Size < 0 || created.Size > 128<<20 {
			return CandidateOwnership{}, failure.ErrHold
		}
		intent.Size = created.Size
		comparison := created
		comparison.State = "CREATE_INTENT"
		comparison.Artifact = ArtifactIdentity{}
		if comparison != intent {
			return CandidateOwnership{}, failure.ErrHold
		}
		if created.State == "READY" {
			if err := inspectCandidateOwnership(ctx, root, created, uid); err != nil {
				return CandidateOwnership{}, err
			}
			if err := revalidateCandidateParent(parent, parentIdentity, parentMount, uid); err != nil {
				return CandidateOwnership{}, err
			}
			return created, nil
		}
		if created.State != "CREATE_INTENT" && created.State != "CREATED" {
			return CandidateOwnership{}, failure.ErrHold
		}
		if created.State == "CREATE_INTENT" && created.Artifact != (ArtifactIdentity{}) {
			return CandidateOwnership{}, failure.ErrHold
		}
	} else {
		before, err := candidateSource(ctx, source, digest, -1)
		if err != nil {
			return CandidateOwnership{}, err
		}
		intent.Size = before.Size
		raw, _ = json.Marshal(intent)
		fresh, err := s.db.PutIfAbsent(OwnershipKey(id), raw)
		if err != nil {
			return CandidateOwnership{}, err
		}
		if !fresh {
			return CandidateOwnership{}, failure.ErrHold
		}
		created = intent
	}
	name := id + ".candidate"
	var f *os.File
	if created.State == "CREATE_INTENT" {
		before, err := candidateSource(ctx, source, digest, intent.Size)
		if err != nil {
			return CandidateOwnership{}, err
		}
		if err := s.checkSpace(root, uint64(before.Size)); err != nil {
			return CandidateOwnership{}, err
		}
		if err := ctx.Err(); err != nil {
			return CandidateOwnership{}, err
		}
		f, err = root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
		if err != nil {
			return CandidateOwnership{}, failure.ErrHold
		}
		defer f.Close()
		// A create-before-record crash stays UNKNOWN; never adopt that pathname.
		identity, err := Artifact(f)
		if err != nil || identity.UID != uid || identity.Mount != parentMount || f.Sync() != nil || dir.Sync() != nil {
			return CandidateOwnership{}, failure.ErrHold
		}
		created.State = "CREATED"
		created.Artifact = identity
		next, _ := json.Marshal(created)
		ok, err := s.db.Replace(OwnershipKey(id), raw, next)
		if err != nil || !ok {
			return CandidateOwnership{}, failure.ErrHold
		}
		raw = next
	} else {
		f, err = root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return CandidateOwnership{}, failure.ErrHold
		}
		defer f.Close()
		current, err := Artifact(f)
		if err != nil || !sameCreatedCandidate(current, created.Artifact, uid, parentMount) {
			return CandidateOwnership{}, failure.ErrHold
		}
		if current.Size == intent.Size {
			hash, err := Hash(ctx, f, current.Size)
			if err != nil {
				return CandidateOwnership{}, err
			}
			after, err := Artifact(f)
			if err != nil || after != current {
				return CandidateOwnership{}, failure.ErrHold
			}
			if hash == digest {
				return s.finishCandidatePublication(ctx, parent, root, dir, f, created, raw, uid)
			}
		}
		if current.Mode.Perm() != 0600 {
			return CandidateOwnership{}, failure.ErrHold
		}
		writable, err := root.OpenFile(name, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			return CandidateOwnership{}, failure.ErrHold
		}
		defer writable.Close()
		opened, err := Artifact(writable)
		if err != nil || opened != current {
			return CandidateOwnership{}, failure.ErrHold
		}
		f = writable
	}
	before, err := candidateSource(ctx, source, digest, intent.Size)
	if err != nil {
		return CandidateOwnership{}, err
	}
	target, err := Artifact(f)
	if err != nil || !sameCreatedCandidate(target, created.Artifact, uid, parentMount) || target.Mode.Perm() != 0600 || before.Device == target.Device && before.Inode == target.Inode {
		return CandidateOwnership{}, failure.ErrHold
	}
	if err := s.checkSpace(root, uint64(before.Size)); err != nil {
		return CandidateOwnership{}, err
	}
	if err := ctx.Err(); err != nil {
		return CandidateOwnership{}, err
	}
	if err := f.Truncate(0); err != nil {
		return CandidateOwnership{}, failure.ErrHold
	}
	buf := make([]byte, 32<<10)
	for offset := int64(0); offset < before.Size; {
		if err := ctx.Err(); err != nil {
			return CandidateOwnership{}, err
		}
		chunk := int64(len(buf))
		if chunk > before.Size-offset {
			chunk = before.Size - offset
		}
		n, err := source.ReadAt(buf[:chunk], offset)
		if n == 0 || err != nil && err != io.EOF {
			return CandidateOwnership{}, failure.ErrHold
		}
		if written, err := f.WriteAt(buf[:n], offset); err != nil || written != n {
			return CandidateOwnership{}, failure.ErrHold
		}
		offset += int64(n)
	}
	after, err := Artifact(source)
	if err != nil || after != before {
		return CandidateOwnership{}, failure.ErrHold
	}
	return s.finishCandidatePublication(ctx, parent, root, dir, f, created, raw, uid)
}

func candidateSource(ctx context.Context, source *os.File, digest string, size int64) (ArtifactIdentity, error) {
	if source == nil {
		return ArtifactIdentity{}, failure.ErrHold
	}
	before, err := Artifact(source)
	if err != nil || size >= 0 && before.Size != size {
		return ArtifactIdentity{}, failure.ErrHold
	}
	hash, err := Hash(ctx, source, before.Size)
	if err != nil {
		return ArtifactIdentity{}, err
	}
	after, err := Artifact(source)
	if err != nil || after != before || hash != digest {
		return ArtifactIdentity{}, failure.ErrHold
	}
	return before, nil
}

func sameCreatedCandidate(current, created ArtifactIdentity, uid uint32, mount uint64) bool {
	return created.Inode != 0 && current.Device == created.Device && current.Inode == created.Inode && current.Mount == created.Mount && current.Mount == mount && current.UID == uid && created.UID == uid && current.Links == 1 && created.Links == 1 && (current.Mode == 0600 || current.Mode == 0400)
}

func revalidateCandidateParent(parent string, expected repopath.DirectoryIdentity, mount uint64, uid uint32) error {
	current, err := repopath.ProtectedDirectoryIdentity(parent, uid)
	if err != nil || current != expected {
		return failure.ErrHold
	}
	dir, err := os.OpenFile(parent, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return failure.ErrHold
	}
	defer dir.Close()
	st, err := dir.Stat()
	if err != nil {
		return failure.ErrHold
	}
	meta, ok := st.Sys().(*syscall.Stat_t)
	if !ok || uint64(meta.Dev) != expected.Device || meta.Ino != expected.Inode {
		return failure.ErrHold
	}
	observed, err := Mount(dir)
	if err != nil || observed != mount {
		return failure.ErrHold
	}
	return nil
}

func (s Store) finishCandidatePublication(ctx context.Context, parent string, root *os.Root, dir, f *os.File, created CandidateOwnership, raw []byte, uid uint32) (CandidateOwnership, error) {
	artifact, err := Artifact(f)
	if err != nil || !sameCreatedCandidate(artifact, created.Artifact, uid, created.ParentMount) || artifact.Size != created.Size {
		return CandidateOwnership{}, failure.ErrHold
	}
	if artifact.Mode.Perm() != 0400 {
		if err := f.Chmod(0400); err != nil {
			return CandidateOwnership{}, failure.ErrHold
		}
	}
	if f.Sync() != nil || dir.Sync() != nil {
		return CandidateOwnership{}, failure.ErrHold
	}
	artifact, err = Artifact(f)
	if err != nil {
		return CandidateOwnership{}, err
	}
	born := created
	born.State = "READY"
	born.Artifact = artifact
	if err := inspectCandidateOwnership(ctx, root, born, uid); err != nil {
		return CandidateOwnership{}, err
	}
	if err := revalidateCandidateParent(parent, born.Parent, born.ParentMount, uid); err != nil {
		return CandidateOwnership{}, err
	}
	if err := ctx.Err(); err != nil {
		return CandidateOwnership{}, err
	}
	ready, _ := json.Marshal(born)
	ok, err := s.db.Replace(OwnershipKey(born.ID), raw, ready)
	if err != nil || !ok {
		return CandidateOwnership{}, failure.ErrHold
	}
	return born, nil
}
