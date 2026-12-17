package artifacts

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Verified exports live under the pipeline state root, never the source
// checkout. Open only a regular descriptor confined to that state root.
func openPublicationExport(root, absolute string, size int64) (*os.File, error) {
	if !filepath.IsAbs(root) || !filepath.IsAbs(absolute) || filepath.Clean(root) != root || filepath.Clean(absolute) != absolute {
		return nil, ErrPublicationIntegrity
	}
	rel, err := filepath.Rel(root, absolute)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return nil, ErrPublicationIntegrity
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil || real != root {
		return nil, ErrPublicationIntegrity
	}
	d, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	prefix := ""
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts {
		prefix = filepath.Join(prefix, part)
		info, e := d.Lstat(prefix)
		if e != nil {
			return nil, e
		}
		if info.Mode()&os.ModeSymlink != 0 || (i < len(parts)-1 && !info.IsDir()) {
			return nil, ErrPublicationIntegrity
		}
	}
	f, err := d.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || (size >= 0 && info.Size() != size) {
		f.Close()
		return nil, ErrPublicationIntegrity
	}
	return f, nil
}
