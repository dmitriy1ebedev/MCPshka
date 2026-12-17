package gomodcache

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"sort"
)

type input struct {
	name string
	size int64
}

// Digest binds the extracted modules and metadata named by committed go.sum.
// It uses the same framing as the old per-workspace cache digest.
func Digest(ctx context.Context, cacheDir string, refs []Ref, maxFiles int, maxBytes int64) (string, error) {
	cache, err := os.OpenRoot(cacheDir)
	if err != nil {
		return "", err
	}
	defer cache.Close()
	var inputs []input
	add := func(name string, info fs.FileInfo) error {
		maxBytes -= info.Size()
		if !info.Mode().IsRegular() || len(inputs) >= maxFiles || maxBytes < 0 {
			return fmt.Errorf("unsafe or oversized module cache input: %s", name)
		}
		inputs = append(inputs, input{name, info.Size()})
		return nil
	}
	for _, ref := range refs {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		escaped := Escape(ref.Path)
		for _, ext := range []string{".mod", ".info", ".ziphash"} {
			name := path.Join("cache", "download", escaped, "@v", ref.Version+ext)
			info, err := cache.Lstat(name)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return "", err
			}
			if err := add(name, info); err != nil {
				return "", err
			}
		}
		dir := escaped + "@" + ref.Version
		info, err := cache.Lstat(dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("unsafe module cache directory: %s", dir)
		}
		err = fs.WalkDir(cache.FS(), dir, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Name() == ".git" || entry.Type()&fs.ModeSymlink != 0 {
				return fmt.Errorf("unsafe module cache entry: %s", name)
			}
			if entry.IsDir() {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			return add(name, info)
		})
		if err != nil {
			return "", err
		}
	}
	sort.Slice(inputs, func(i, j int) bool { return inputs[i].name < inputs[j].name })
	digest := sha256.New()
	for _, entry := range inputs {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		f, err := cache.Open(entry.name)
		if err != nil {
			return "", err
		}
		h := sha256.New()
		n, err := io.Copy(h, io.LimitReader(f, entry.size+1))
		f.Close()
		if err != nil {
			return "", err
		}
		if n != entry.size {
			return "", fmt.Errorf("module cache input changed: %s", entry.name)
		}
		fmt.Fprintf(digest, "%s%c%x%c", entry.name, 0, h.Sum(nil), 0)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}
