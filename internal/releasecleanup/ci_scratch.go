package releasecleanup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/ciscratch"
)

const staleAge = 24 * time.Hour

func planCIScratch(ctx context.Context, plan *ReleaseCleanupPlan, parent string, uid uint32) error {
	if parent == "" {
		return nil
	}
	info, err := os.Lstat(parent)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uid || info.Mode().Perm()&0022 != 0 {
		return errors.New("unsafe CI scratch root")
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), ciscratch.Prefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Sys().(*syscall.Stat_t).Uid != uid || time.Since(info.ModTime()) <= staleAge {
			continue
		}
		path := filepath.Join(parent, entry.Name())
		lock, err := ciscratch.Lock(path, syscall.LOCK_EX)
		if err != nil {
			continue
		}
		lock.Close()
		plan.Items = append(plan.Items, ReleaseCleanupItem{
			Path: path, Action: "delete", Reason: "unlocked CI scratch older than 24h", identity: info, ciScratch: true,
		})
	}
	return nil
}

func (c *cleaner) removeCIScratch(ctx context.Context, item ReleaseCleanupItem) error {
	lock, err := ciscratch.Lock(item.Path, syscall.LOCK_EX)
	if err != nil {
		return err
	}
	defer lock.Close()
	info, err := lock.Stat()
	if err != nil || !os.SameFile(item.identity, info) {
		return errors.New("CI scratch identity changed")
	}
	return PreserveOrphanAge(item.Path, func() error {
		if err := c.revalidateCleanupItem(ctx, item); err != nil {
			return err
		}
		return Remove(ctx, item.Path)
	})
}
