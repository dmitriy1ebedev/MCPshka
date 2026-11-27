package repopath

import (
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
	"mcpshka/internal/failure"
)

// DirectoryIdentity pins a directory by path, device and inode.
// The common_dir field is retained in persisted ownership records.
type DirectoryIdentity struct {
	CommonDir string `json:"common_dir"`
	Device    uint64 `json:"device"`
	Inode     uint64 `json:"inode"`
}

// ProtectedDirectoryIdentity pins an existing canonical 0700 directory owned by owner.
func ProtectedDirectoryIdentity(path string, owner uint32) (DirectoryIdentity, error) {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		return DirectoryIdentity{}, failure.ErrHold
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return DirectoryIdentity{}, failure.ErrHold
	}
	fd, err := unix.Open(path, unix.O_PATH|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return DirectoryIdentity{}, failure.ErrHold
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Uid != owner || st.Mode&0777 != 0700 {
		return DirectoryIdentity{}, failure.ErrHold
	}
	return DirectoryIdentity{CommonDir: path, Device: uint64(st.Dev), Inode: st.Ino}, nil
}
