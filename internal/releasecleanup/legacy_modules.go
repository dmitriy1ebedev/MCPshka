package releasecleanup

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"mcpshka/internal/gomodcache"
)

func planLegacyModules(ctx context.Context, plan *ReleaseCleanupPlan, roots []string, uid uint32, proc string) error {
	if len(roots) == 0 {
		return nil
	}
	busy := gomodcache.ActiveGoProcess(proc)
	for _, path := range roots {
		info, err := legacyModuleDir(path, uid)
		if os.IsNotExist(err) {
			continue
		}
		item := ReleaseCleanupItem{Path: path, Action: "keep", identity: info, legacyProc: proc, uid: uid}
		if err == nil {
			err = protectMounts(path)
		}
		if err != nil {
			item.Reason = err.Error()
			plan.Items = append(plan.Items, item)
			continue
		}
		if busy == "" {
			item.Action, item.Reason = "delete", "retired native Go module cache"
		} else {
			item.Reason = "running Go toolchain or unavailable process inventory: " + busy
		}
		err = filepath.WalkDir(path, func(_ string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Type().IsRegular() {
				st, err := entry.Info()
				if err != nil {
					return err
				}
				item.Bytes += st.Size()
			}
			return nil
		})
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			item.Action, item.Reason = "keep", err.Error()
		}
		plan.Items = append(plan.Items, item)
	}
	return nil
}

func legacyModuleDir(path string, uid uint32) (os.FileInfo, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, err
	}
	if real != path {
		return nil, errors.New("legacy module cache path traverses a symlink")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != uid {
		return nil, errors.New("unowned legacy module cache")
	}
	return info, nil
}

func (c *cleaner) removeLegacyModules(ctx context.Context, item ReleaseCleanupItem) error {
	if name := gomodcache.ActiveGoProcess(item.legacyProc); name != "" {
		return fmt.Errorf("Go toolchain busy: %s", name)
	}
	if _, err := legacyModuleDir(item.Path, item.uid); err != nil {
		return err
	}
	if err := c.revalidateCleanupItem(ctx, item); err != nil {
		return err
	}
	if err := protectMounts(item.Path); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "/usr/bin/go", "clean", "-modcache")
	cmd.Dir = "/"
	cmd.Env = []string{"HOME=/nonexistent", "PATH=/usr/bin:/bin", "GOENV=off", "GOTOOLCHAIN=local", "GOPROXY=off", "GOMODCACHE=" + item.Path}
	// Go handles read-only module trees. Let only the service UID traverse
	// the service-owned path, even when this worker runs as root.
	if uint32(os.Geteuid()) != item.uid {
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: item.uid, Gid: item.uid}}
	}
	return cmd.Run()
}
