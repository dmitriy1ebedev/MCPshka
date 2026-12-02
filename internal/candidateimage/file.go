package candidateimage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
	"mcpshka/internal/failure"
)

type ArtifactIdentity struct {
	Device, Inode, Mount, Links uint64
	UID                         uint32
	Mode                        os.FileMode
	Size, Mtime, Ctime          int64
}

func Mount(f *os.File) (uint64, error) {
	var st unix.Statx_t
	if unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, unix.STATX_MNT_ID, &st) != nil || st.Mask&unix.STATX_MNT_ID == 0 {
		return 0, failure.ErrHold
	}
	return st.Mnt_id, nil
}

func Artifact(f *os.File) (ArtifactIdentity, error) {
	info, err := f.Stat()
	if err != nil {
		return ArtifactIdentity{}, failure.ErrHold
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.Mode().IsRegular() || st.Nlink != 1 || info.Size() < 0 || info.Size() > 128<<20 {
		return ArtifactIdentity{}, failure.ErrHold
	}
	mount, err := Mount(f)
	if err != nil {
		return ArtifactIdentity{}, err
	}
	return ArtifactIdentity{uint64(st.Dev), st.Ino, mount, uint64(st.Nlink), st.Uid, info.Mode(), info.Size(), info.ModTime().UnixNano(), st.Ctim.Sec*1e9 + st.Ctim.Nsec}, nil
}

func Hash(ctx context.Context, f *os.File, size int64) (string, error) {
	h := sha256.New()
	buf := make([]byte, 32<<10)
	for offset := int64(0); offset < size; {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		chunk := int64(len(buf))
		if chunk > size-offset {
			chunk = size - offset
		}
		n, err := f.ReadAt(buf[:chunk], offset)
		if n == 0 || err != nil && err != io.EOF {
			return "", failure.ErrHold
		}
		h.Write(buf[:n])
		offset += int64(n)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func ProtectedImageHash(ctx context.Context, path string, uid uint32) (string, error) {
	started := time.Now()
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", failure.Hold(failure.EvidenceMissing, "PROTECTED_IMAGE_UNAVAILABLE", "candidate.protectedImageHash", "protected image unavailable", err)
	}
	defer f.Close()
	before, err := Artifact(f)
	if err != nil || before.UID != uid {
		return "", failure.Hold(failure.PolicyDenied, "PROTECTED_IMAGE_OWNER", "candidate.protectedImageHash", "protected image metadata or owner invalid", err)
	}
	hash, err := Hash(ctx, f, before.Size)
	if err != nil {
		return "", failure.ContextFailure(ctx, "candidate.protectedImageHash", started, err)
	}
	after, err := Artifact(f)
	pathInfo, pathErr := os.Lstat(path)
	if err != nil || before != after || pathErr != nil || !pathInfo.Mode().IsRegular() {
		return "", failure.Hold(failure.FencedUnknown, "PROTECTED_IMAGE_CHANGED", "candidate.protectedImageHash", "protected image changed during hashing", err)
	}
	st, ok := pathInfo.Sys().(*syscall.Stat_t)
	if !ok || uint64(st.Dev) != before.Device || st.Ino != before.Inode || st.Ctim.Sec*1e9+st.Ctim.Nsec != before.Ctime {
		return "", failure.Hold(failure.FencedUnknown, "PROTECTED_IMAGE_IDENTITY", "candidate.protectedImageHash", "protected image inode or ctime changed", nil)
	}
	return hash, nil
}
