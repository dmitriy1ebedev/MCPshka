package releasecleanup

// Per-item safety checks and removal of the release cleanup plan.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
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
func (c *cleaner) orphanCleanupSafe(ctx context.Context, layout Layout, id, path string, trees, images, installed map[string]bool, current *Upgrade) bool {
	if !permitrecord.ValidID(id) {
		return false
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || time.Since(info.ModTime()) < 24*time.Hour {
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
		if json.Unmarshal(raw, &r) != nil || r.BuildPermit != id || !installed[r.BinarySHA] || images[r.BinarySHA] || r.BinarySHA == current.Image || r.BinarySHA == current.Previous {
			return false
		}
	} else if !os.IsNotExist(err) {
		return false
	}
	lock, err := PermitLock(layout.Authority, id, layout.UID, false)
	if err != nil {
		return false
	}
	if lock != nil {
		lock.Close()
	}
	return ctx.Err() == nil
}

func (c *cleaner) removeReleaseCleanupItem(ctx context.Context, item ReleaseCleanupItem) (resultErr error) {
	if item.orphanID != "" {
		lock, err := PermitLock(item.authority, item.orphanID, item.uid, true)
		if err != nil {
			return err
		}
		defer lock.Close()
		// A permit can be created after planning. Recheck while launch is fenced.
		if _, err = c.db.GetContext(ctx, permitrecord.Key(permitrecord.Pin{PermitID: item.orphanID})); !os.IsNotExist(err) {
			if err != nil {
				return err
			}
			return errors.New("orphan acquired a permit")
		}
		return PreserveOrphanAge(item.orphanRoot, func() error {
			if err := c.revalidateCleanupItem(ctx, item); err != nil {
				return err
			}
			return Remove(ctx, item.Path)
		})
	}
	if item.permit != nil && strings.HasSuffix(item.Path, ".lock") && item.authority != "" {
		lock, err := PermitLock(item.authority, item.permit.Pin.PermitID, item.uid, false)
		if err != nil || lock == nil {
			return err
		}
		defer lock.Close()
		info, err := lock.Stat()
		if err != nil || !os.SameFile(item.identity, info) {
			return errors.New("permit lock identity changed")
		}
	}
	if err := c.revalidateCleanupItem(ctx, item); err != nil {
		return err
	}
	return Remove(ctx, item.Path)
}

// Scratch can outlive a stopped worker. Keep held, live and release-related
// data; orphan cleanup uses the same evidence and lock checks as workspaces.
func (c *cleaner) planPermitRemainders(ctx context.Context, plan *ReleaseCleanupPlan, layout Layout, snapshots map[string]permitrecord.Snapshot, keep, trees, images, installed map[string]bool, current *Upgrade, add func(string, bool, string)) error {
	scratch := filepath.Join(layout.Authority, "scratch")
	entries, err := os.ReadDir(scratch)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !permitrecord.ValidID(id) || keep[id] {
			continue
		}
		path := filepath.Join(scratch, id)
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) < 24*time.Hour {
			continue
		}
		s, known := snapshots[id]
		switch {
		case known && s.State == "FENCED":
			add(path, true, "fenced sandbox scratch older than 24h outside retained releases")
		case !known && c.orphanCleanupSafe(ctx, layout, id, path, trees, images, installed, current):
			before := len(plan.Items)
			add(path, true, "orphan sandbox scratch older than 24h with free lock")
			if len(plan.Items) > before {
				item := &plan.Items[before]
				item.orphanID, item.orphanRoot, item.authority, item.uid = id, path, layout.Authority, layout.UID
			}
		}
	}
	for id, s := range snapshots {
		if s.State != "FENCED" || keep[id] {
			continue
		}
		path := filepath.Join(layout.Authority, id+".lock")
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) < 24*time.Hour {
			continue
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != layout.UID || st.Nlink != 1 || info.Mode().Perm()&0077 != 0 {
			continue
		}
		before := len(plan.Items)
		add(path, true, "fenced permit lock older than 24h outside retained releases")
		if len(plan.Items) > before {
			plan.Items[before].authority, plan.Items[before].uid = layout.Authority, layout.UID
		}
	}
	return nil
}
