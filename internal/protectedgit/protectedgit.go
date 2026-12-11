// Package protectedgit checks that a protected Git store is root-owned,
// unwritable by others and free of links before the broker trusts it.
// Moved out of internal/executor (0.27.0 REFACTOR); Inspect adds a short
// memo so one maintenance cycle over many integration refs walks the store
// once, not once per ref (MCP-344: 87 % broker CPU on 21k loose objects).
package protectedgit

import (
	"context"
	"sync"
	"time"

	"io"
	"log/slog"
	"mcpshka/internal/failure"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// ErrHold is the executor HOLD sentinel.
var ErrHold = failure.ErrHold

const (
	protectedTreeLimit = 100000
	protectedTreeWarn  = 50000
)

// VerifyStorage is a prerequisite, not admission authority.
// It does not prove that an old writer has no inherited writable descriptors.
// A caller must also hold a sealed born-protected repository registration and
// the exact integration generation before treating this as a writer fence.
func VerifyStorage(ctx context.Context, commonDir string, device, inode uint64) error {
	if os.Geteuid() != 0 || !filepath.IsAbs(commonDir) || filepath.Clean(commonDir) != commonDir ||
		!strings.HasPrefix(commonDir, "/root/repos/") || device == 0 || inode == 0 {
		return ErrHold
	}
	fd, err := unix.Open("/", unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrHold
	}
	defer func() { unix.Close(fd) }()
	var ancestry unix.Stat_t
	if unix.Fstat(fd, &ancestry) != nil || ancestry.Uid != 0 || ancestry.Mode&0022 != 0 {
		return ErrHold
	}
	for _, part := range strings.Split(strings.TrimPrefix(commonDir, "/"), "/") {
		if err := ctx.Err(); err != nil {
			return err
		}
		next, err := unix.Openat(fd, part, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return ErrHold
		}
		unix.Close(fd)
		fd = next
		var st unix.Stat_t
		if unix.Fstat(fd, &st) != nil || st.Uid != 0 || st.Mode&0022 != 0 {
			return ErrHold
		}
	}
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || uint64(st.Dev) != device || st.Ino != inode {
		return ErrHold
	}
	remaining := protectedTreeLimit
	return scanProtectedGitFD(ctx, fd, 0, uint64(st.Dev), &remaining, 0)
}

// The owner argument is private so unprivileged tests can exercise real kernel
// metadata. The production entry above always requires root ownership.
func ScanTree(ctx context.Context, path string, owner uint32, limit int) error {
	_, err := scanTreeUsage(ctx, path, owner, limit)
	return err
}

func scanTreeUsage(ctx context.Context, path string, owner uint32, limit int) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if limit < 1 || limit > protectedTreeLimit {
		return 0, ErrHold
	}
	fd, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return 0, ErrHold
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil {
		return 0, ErrHold
	}
	remaining := limit
	if err := scanProtectedGitFD(ctx, fd, owner, uint64(st.Dev), &remaining, 0); err != nil {
		return 0, err
	}
	return limit - remaining, nil
}

func shouldWarnHeadroom(entries int) bool { return entries >= protectedTreeWarn }

func scanProtectedGitFD(ctx context.Context, fd int, owner uint32, device uint64, remaining *int, depth int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if *remaining < 1 || depth > 128 {
		return ErrHold
	}
	*remaining--
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != owner || st.Mode&0022 != 0 || uint64(st.Dev) != device {
		return ErrHold
	}
	switch st.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		if st.Nlink != 1 {
			return ErrHold
		}
		return nil
	case unix.S_IFDIR:
	default:
		return ErrHold
	}
	// Reopen the pinned directory, never its potentially replaced pathname.
	directory, err := unix.Openat(fd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return ErrHold
	}
	file := os.NewFile(uintptr(directory), "protected-git-directory")
	defer file.Close()
	for {
		names, err := file.Readdirnames(64)
		if err != nil && err != io.EOF {
			return ErrHold
		}
		for _, name := range names {
			if err := ctx.Err(); err != nil {
				return err
			}
			child, err := unix.Openat(directory, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				return ErrHold
			}
			check := scanProtectedGitFD(ctx, child, owner, device, remaining, depth+1)
			unix.Close(child)
			if check != nil {
				return check
			}
		}
		if err == io.EOF {
			return nil
		}
	}
}

// inspectTTL bounds how long a successful walk of an unchanged store is
// reused. Only root may change a root-owned 0755 tree, so the memo trusts
// nobody new; a failed walk is never memoized.
const inspectTTL = 2 * time.Minute

type inspectKey struct {
	path          string
	owner         uint32
	device, inode uint64
}

var (
	inspectMu   sync.Mutex
	inspectSeen = map[inspectKey]time.Time{}
)

// Inspect is ScanTree with the full 100k budget, reusing a success of the
// same store identity for inspectTTL.
func Inspect(ctx context.Context, path string, owner uint32, device, inode uint64) error {
	key := inspectKey{path, owner, device, inode}
	inspectMu.Lock()
	at, ok := inspectSeen[key]
	inspectMu.Unlock()
	if ok && time.Since(at) < inspectTTL {
		return ctx.Err()
	}
	entries, err := scanTreeUsage(ctx, path, owner, protectedTreeLimit)
	if err != nil {
		return err
	}
	if shouldWarnHeadroom(entries) {
		// The value comes from the same validated walk. Paths, names and
		// object contents are never logged; cached lookups emit no warning.
		slog.WarnContext(ctx, "protected Git inspection nearing entry budget", "entries", entries, "limit", protectedTreeLimit)
	}
	inspectMu.Lock()
	if len(inspectSeen) > 64 {
		inspectSeen = map[inspectKey]time.Time{}
	}
	inspectSeen[key] = time.Now()
	inspectMu.Unlock()
	return nil
}
