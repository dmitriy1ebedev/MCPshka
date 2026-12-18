package releaseprep

import (
	"io"
	"os"
	"syscall"

	"mcpshka/internal/failure"
)

// ReadLocalFile reads a bounded regular file pinned to its owner.
func ReadLocalFile(path string, limit int64, owner uint32) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Uid != owner || st.Nlink != 1 || st.Size > limit {
		return nil, failure.Hold(failure.PolicyDenied, "LOCAL_FILE_UNSAFE", "release.localRead", "local file owner, type, links or size invalid", nil)
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	var after syscall.Stat_t
	if err != nil || int64(len(raw)) != st.Size || syscall.Fstat(fd, &after) != nil || st.Mtim != after.Mtim || st.Ctim != after.Ctim || st.Size != after.Size {
		return nil, failure.Hold(failure.FencedUnknown, "LOCAL_FILE_CHANGED", "release.localRead", "local file changed or incomplete read", err)
	}
	return raw, nil
}
