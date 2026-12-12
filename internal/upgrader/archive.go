package upgrader

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// PlanArchive is the protected copy of a release plan for the hardened root
// broker: its unit mounts an empty tmpfs over /root, so a recovery receipt
// could not be checked against the original plan there (MCP-371 stayed HOLD
// although the pair was restored). The copy is root-owned and is still
// checked against plan_sha256 from the receipt, so it is equivalent to the
// original file even though it lives outside /root.
func (p Paths) PlanArchive(version string) string {
	return filepath.Join(p.ReleaseReports, "plans", "mcpshka-coordinated-release-"+version+".json")
}

// ArchivePlans copies every protected plan once. Callers keep a failed copy
// from blocking an install: a missing copy only leaves an old receipt
// unverified; a differing copy is a real conflict and stops the sweep.
func (p Paths) ArchivePlans(owner int) error {
	if os.Geteuid() != owner {
		return errors.New("plan archive requires root")
	}
	entries, err := os.ReadDir(p.Bin)
	if err != nil {
		return err
	}
	dir := filepath.Dir(p.PlanArchive("0.0.0"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := rootDir(dir, owner); err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasPrefix(name, "mcpshka-coordinated-release-") || !strings.HasSuffix(name, ".json") {
			continue
		}
		version := strings.TrimSuffix(strings.TrimPrefix(name, "mcpshka-coordinated-release-"), ".json")
		if !VersionRE.MatchString(version) {
			continue
		}
		raw, err := Read(filepath.Join(p.Bin, name), owner, 16384)
		if err != nil {
			return err
		}
		dst := p.PlanArchive(version)
		existing, err := Read(dst, owner, 16384)
		switch {
		case err == nil:
			if !bytes.Equal(existing, raw) {
				return errors.New("archived plan differs: " + name)
			}
		case errors.Is(err, os.ErrNotExist):
			if err := create(dst, raw); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return nil
}
