package candidateimage

import (
	"context"
	"os"
	"syscall"
	"time"

	"mcpshka/internal/failure"
)

const CandidateDeploymentLock = "/run/mcpshka-self-deploy.lock"

func WithDeploymentLock(ctx context.Context, fn func() error) error {
	started := time.Now()
	if ctx.Err() != nil {
		return failure.ContextFailure(ctx, "candidate.withCandidateDeploymentLock", started, ctx.Err())
	}
	parent, err := os.Lstat("/run")
	if err != nil || !parent.IsDir() || parent.Mode()&os.ModeSymlink != 0 || parent.Mode().Perm()&0022 != 0 {
		return failure.Hold(failure.PolicyDenied, "DEPLOY_LOCK_PARENT_UNSAFE", "candidate.withCandidateDeploymentLock", "deployment lock parent unsafe", err)
	}
	pst, ok := parent.Sys().(*syscall.Stat_t)
	if !ok || pst.Uid != 0 {
		return failure.Hold(failure.PolicyDenied, "DEPLOY_LOCK_PARENT_OWNER", "candidate.withCandidateDeploymentLock", "deployment lock parent owner invalid", nil)
	}
	fd, err := syscall.Open(CandidateDeploymentLock, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return failure.Hold(failure.EvidenceMissing, "DEPLOY_LOCK_MISSING", "candidate.withCandidateDeploymentLock", "deployment lock unavailable", err)
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Uid != 0 || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Mode&07777 != 0600 || st.Nlink != 1 {
		return failure.Hold(failure.PolicyDenied, "DEPLOY_LOCK_UNSAFE", "candidate.withCandidateDeploymentLock", "deployment lock owner, type, links or mode invalid", nil)
	}
	if err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if err != syscall.EWOULDBLOCK && err != syscall.EAGAIN {
			return failure.Hold(failure.Transient, "DEPLOY_LOCK_FAILED", "candidate.withCandidateDeploymentLock", "deployment lock failed", err)
		}
		return failure.Hold(failure.OwnerBusy, "DEPLOY_LOCK_BUSY", "candidate.withCandidateDeploymentLock", "deployment lock held by another operation", err)
	}
	defer syscall.Flock(fd, syscall.LOCK_UN)
	current, err := os.Lstat(CandidateDeploymentLock)
	if err != nil || !current.Mode().IsRegular() {
		return failure.Hold(failure.FencedUnknown, "DEPLOY_LOCK_PATH_CHANGED", "candidate.withCandidateDeploymentLock", "deployment lock path changed", err)
	}
	cst, ok := current.Sys().(*syscall.Stat_t)
	if !ok || cst.Dev != st.Dev || cst.Ino != st.Ino {
		return failure.Hold(failure.FencedUnknown, "DEPLOY_LOCK_IDENTITY_CHANGED", "candidate.withCandidateDeploymentLock", "deployment lock inode changed", nil)
	}
	return fn()
}
