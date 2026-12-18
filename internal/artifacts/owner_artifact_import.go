package artifacts

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

const ownerArtifactImportRoot = "/var/lib/mcpshka/owner-artifact-imports"

// OwnerArtifactImport is only loaded from the protected operator manifest.
// The key is the SHA-256 and the filename in the fixed private spool.
type OwnerArtifactImport struct {
	Name      string    `json:"name"`
	Size      int64     `json:"size"`
	ExpiresAt time.Time `json:"expires_at"`
}

func validateOwnerArtifactImports(grants map[string]OwnerArtifactImport) error {
	if len(grants) > 16 {
		return fmt.Errorf("too many owner artifact imports")
	}
	for id, g := range grants {
		if !publicationDigest.MatchString(id) || !pubName(g.Name) || g.Size < 0 || g.Size > 2<<30 || g.ExpiresAt.IsZero() {
			return fmt.Errorf("invalid owner artifact import grant")
		}
	}
	return nil
}

// ResolveApprovedImports exposes approved IDs, never caller-selected paths.
// The publication store re-checks SHA-256 while staging the descriptor.
func (c OwnerArtifactProvision) ResolveApprovedImports(ids []string, now time.Time, ttl time.Duration) ([]PublicationInput, error) {
	return c.resolveApprovedImports(ownerArtifactImportRoot, ids, now, ttl)
}

func (c OwnerArtifactProvision) resolveApprovedImports(root string, ids []string, now time.Time, ttl time.Duration) ([]PublicationInput, error) {
	if len(ids) == 0 || len(ids) > maxPublicationFiles || ttl < time.Minute || ttl > maxPublicationTTL {
		return nil, ErrPublicationIntegrity
	}
	out := make([]PublicationInput, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		grant, ok := c.ApprovedImports[id]
		if !ok || seen[id] || !publicationDigest.MatchString(id) || !pubName(grant.Name) || grant.Size < 0 || grant.Size > 2<<30 || !now.Before(grant.ExpiresAt) || now.Add(ttl).After(grant.ExpiresAt) {
			return nil, fmt.Errorf("approved artifact import missing, invalid, or expires before the download")
		}
		seen[id] = true
		out = append(out, PublicationInput{Name: grant.Name, Size: grant.Size, SHA256: id, Open: func() (io.ReadCloser, error) {
			dir, err := os.Lstat(root)
			if err != nil || !dir.IsDir() || dir.Mode().Perm() != 0700 || !ownerArtifactServiceOwned(dir) {
				return nil, ErrPublicationIntegrity
			}
			f, err := openPublicationExport(root, filepath.Join(root, id), grant.Size)
			if err != nil {
				return nil, err
			}
			info, err := f.Stat()
			if err != nil || info.Mode().Perm() != 0600 || !ownerArtifactServiceOwned(info) {
				f.Close()
				return nil, ErrPublicationIntegrity
			}
			return f, nil
		}})
	}
	return out, nil
}

func ownerArtifactServiceOwned(info os.FileInfo) bool {
	owner, ok := info.Sys().(*syscall.Stat_t)
	return ok && owner.Uid == uint32(os.Geteuid()) && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}
