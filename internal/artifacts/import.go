package artifacts

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
)

// ImportFile seals an already opened local file into the owner's inbox the
// same way begin/chunk/finish would, without its bytes passing through the
// model. Audit 07.12: a 72 KB file went through base64 in three tries, and
// storage_upload had no route for a project file (MCP-280, A-4).
func (i *Inbox) ImportFile(owner, key, name string, f *os.File) (Upload, error) {
	st, err := f.Stat()
	if err != nil {
		return Upload{}, err
	}
	if !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > MaxUploadSize {
		return Upload{}, errors.New("file must be a non-empty regular file up to 16 MiB")
	}
	size := st.Size()
	h := sha256.New()
	if n, err := io.Copy(h, io.NewSectionReader(f, 0, size)); err != nil || n != size {
		return Upload{}, errors.New("file changed while reading")
	}
	up, err := i.Begin(owner, key, name, size, hex.EncodeToString(h.Sum(nil)))
	if err != nil || up.State == "ready" {
		return up, err
	}
	buf := make([]byte, MaxUploadChunk)
	for up.Offset < size {
		n, err := f.ReadAt(buf[:min(int64(len(buf)), size-up.Offset)], up.Offset)
		if n == 0 {
			return up, errors.Join(errors.New("file shrank while importing"), err)
		}
		if up, err = i.Chunk(owner, up.ID, up.Offset, buf[:n]); err != nil {
			return up, err
		}
	}
	return i.Finish(owner, up.ID)
}
