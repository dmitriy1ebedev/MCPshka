package filesystem

import (
	"errors"
	"io"
	"os"
	"syscall"
)

// CopyFile copies one regular file inside the allowed roots on the server and
// publishes it with the fs_write checks. Audit 07.12 (A-4): cp into a worktree
// was refused, so 72 KB went through base64 in the chat in three tries.
func (s *Service) CopyFile(source, destination, expectedSHA string) (AtomicWriteResult, error) {
	real, err := s.policy.ResolveExisting(source)
	if err != nil {
		return AtomicWriteResult{}, err
	}
	f, err := os.OpenFile(real, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return AtomicWriteResult{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return AtomicWriteResult{}, err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > MaxPatchFileSize {
		return AtomicWriteResult{}, errors.New("source must be a non-empty regular file up to 4 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxPatchFileSize+1))
	if err != nil {
		return AtomicWriteResult{}, err
	}
	if int64(len(data)) != st.Size() {
		return AtomicWriteResult{}, errors.New("source changed while copying")
	}
	out, err := s.atomicWriteData(destination, data, expectedSHA, false)
	if err == nil {
		s.operationAudit("fs_copy", map[string]any{"source": real, "destination": out.Path, "sha256": out.NewSHA256})
	}
	return out, err
}
