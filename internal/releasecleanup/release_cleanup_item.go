package releasecleanup

// Per-item safety checks and removal of the release cleanup plan.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/releaseprep"
)

func validCleanupUpgrade(u Upgrade) bool {
	return cleanupVersion.MatchString(u.Version) && cleanupVersion.MatchString(u.CurrentVersion) &&
		permitrecord.ValidID(u.Operation) && digestPattern.MatchString(u.Image) &&
		digestPattern.MatchString(u.Previous) && digestPattern.MatchString(u.Broker) &&
		digestPattern.MatchString(u.PreviousBroker) && (u.Tree == "" || commitPattern.MatchString(u.Tree))
}

// Staging belongs to the service user. Only a completed paired release can
// authorize that owner's bytes; arbitrary service files are never evidence.
func cleanupBinImageHash(ctx context.Context, path string, layout Layout, upgrades []Upgrade) (string, error) {
	digest, err := candidateimage.ProtectedImageHash(ctx, path, layout.UID)
	if err == nil {
		return digest, nil
	}
	match := cleanupBinary.FindStringSubmatch(filepath.Base(path))
	if match == nil || !strings.HasSuffix(path, ".candidate") {
		return "", err
	}
	digest, serviceErr := candidateimage.ProtectedImageHash(ctx, path, layout.CandidateUID)
	if serviceErr != nil {
		return "", serviceErr
	}
	for _, u := range upgrades {
		if u.Version != match[1] || (u.State != "SUCCEEDED" && u.State != "ROLLED_BACK") {
			continue
		}
		expected := u.Image
		if strings.HasPrefix(filepath.Base(path), "mcpshka-broker-") {
			expected = u.Broker
		}
		if digest == expected && strings.HasSuffix(path, "."+digest[:12]+".candidate") {
			return digest, nil
		}
	}
	return "", errors.New("service candidate has no completed release hash binding")
}

// Absence of a permit is not enough: age, release evidence and the shared
// executor lock must all agree. Existing but unreadable evidence is preserved.
const abandonedAge = 7 * 24 * time.Hour

func (c *cleaner) orphanCleanupSafe(ctx context.Context, layout Layout, id, path string, trees, images, installed map[string]bool, current *Upgrade) bool {
	if !permitrecord.ValidID(id) {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || time.Since(info.ModTime()) <= staleAge {
		return false
	}
	m, err := layout.ReadManifest(id)
	if err != nil {
		if _, statErr := os.Lstat(filepath.Join(layout.Authority, id+".manifest.json")); !os.IsNotExist(statErr) {
			return false
		}
	} else if m.Source != nil && trees[m.Source.Tree] {
		return false
	}
	receipt := filepath.Join(layout.Authority, "release-artifacts", id, "receipt.json")
	raw, err := releaseprep.ReadLocalFile(receipt, 8192, layout.UID)
	if err == nil {
		var r releaseprep.LocalReceipt
		if json.Unmarshal(raw, &r) != nil || r.BuildPermit != id || images[r.BinarySHA] || r.BinarySHA == current.Image || r.BinarySHA == current.Previous {
			return false
		}
		// A build never installed is an abandoned attempt once it is a week
		// old (0.27.0 R-9: 7 of them held 530 MB); a younger one may still be
		// waiting for its Face ID window.
		if !installed[r.BinarySHA] && time.Since(info.ModTime()) <= abandonedAge {
			return false
		}
	} else if !os.IsNotExist(err) {
		return false
	}
	return ctx.Err() == nil && lockAvailable(layout, id)
}

func (c *cleaner) removeReleaseCleanupItem(ctx context.Context, item ReleaseCleanupItem) error {
	if item.legacyProc != "" {
		return c.removeLegacyModules(ctx, item)
	}
	if item.ciScratch {
		return c.removeCIScratch(ctx, item)
	}
	isLock := strings.HasSuffix(item.Path, ".lock") && filepath.Dir(item.Path) == item.authority
	if item.orphanID != "" || item.permit != nil && item.authority != "" {
		id := item.orphanID
		if item.permit != nil {
			id = item.permit.Pin.PermitID
		}
		lock, err := PermitLock(item.authority, id, item.uid, item.orphanID != "" && !isLock)
		if err != nil {
			return err
		}
		if lock != nil {
			defer lock.Close()
		}
		if isLock {
			if lock == nil {
				return errors.New("permit lock disappeared")
			}
			info, err := lock.Stat()
			if err != nil || !os.SameFile(item.identity, info) {
				return errors.New("permit lock identity changed")
			}
		}
		if item.orphanID != "" {
			// A permit can be created after planning. Recheck while launch is fenced.
			if _, err := c.db.GetContext(ctx, permitrecord.Key(permitrecord.Pin{PermitID: id})); !os.IsNotExist(err) {
				if err != nil {
					return err
				}
				return errors.New("orphan acquired a permit")
			}
			if isLock && !standaloneLock(item.authority, id) {
				return errors.New("orphan lock acquired permit data")
			}
		}
	}
	remove := func() error {
		if err := c.revalidateCleanupItem(ctx, item); err != nil {
			return err
		}
		return Remove(ctx, item.Path)
	}
	if item.orphanRoot != "" {
		return PreserveOrphanAge(item.orphanRoot, remove)
	}
	return remove()
}

func standaloneLock(authority, id string) bool {
	for _, path := range []string{id + ".manifest.json", "workspaces/" + id, "scratch/" + id, "release-artifacts/" + id, "pipeline-artifacts/" + id} {
		if _, err := os.Lstat(filepath.Join(authority, path)); !os.IsNotExist(err) {
			return false
		}
	}
	return true
}

func lockAvailable(layout Layout, id string) bool {
	lock, err := PermitLock(layout.Authority, id, layout.UID, false)
	if lock != nil {
		lock.Close()
	}
	return err == nil
}

// Scratch and locks are transient. Fenced release receipts and rollback
// images live elsewhere, and active or unproven workers keep their scratch.
func (c *cleaner) planPermitRemainders(ctx context.Context, plan *ReleaseCleanupPlan, layout Layout, snapshots map[string]permitrecord.Snapshot, trees, images, installed map[string]bool, current *Upgrade, add func(string, bool, string)) error {
	scratch := filepath.Join(layout.Authority, "scratch")
	entries, err := os.ReadDir(scratch)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		id := entry.Name()
		if !entry.IsDir() || !permitrecord.ValidID(id) {
			continue
		}
		path := filepath.Join(scratch, id)
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) <= staleAge {
			continue
		}
		s, known := snapshots[id]
		before := len(plan.Items)
		if known && s.State == "FENCED" && lockAvailable(layout, id) {
			add(path, true, "fenced sandbox scratch older than 24h")
		} else if !known && c.orphanCleanupSafe(ctx, layout, id, path, trees, images, installed, current) {
			add(path, true, "orphan sandbox scratch older than 24h with free lock")
		}
		if len(plan.Items) > before {
			item := &plan.Items[before]
			item.orphanRoot = path
			if !known {
				item.orphanID, item.authority, item.uid = id, layout.Authority, layout.UID
			}
		}
	}
	entries, err = os.ReadDir(layout.Authority)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		id, isLock := strings.CutSuffix(entry.Name(), ".lock")
		if !isLock || !entry.Type().IsRegular() || !permitrecord.ValidID(id) {
			continue
		}
		s, known := snapshots[id]
		if known && s.State != "FENCED" || !known && !standaloneLock(layout.Authority, id) {
			continue
		}
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) <= staleAge || !lockAvailable(layout, id) {
			continue
		}
		before := len(plan.Items)
		add(filepath.Join(layout.Authority, entry.Name()), true, "inactive permit lock older than 24h")
		if !known && len(plan.Items) > before {
			plan.Items[before].orphanID, plan.Items[before].authority, plan.Items[before].uid = id, layout.Authority, layout.UID
		}
	}
	return nil
}
