package gitobjects

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mcpshka/internal/permitrecord"
	"os"
	"path/filepath"
	"sync"
)

// Verified commits survive restarts (MCP-338): after a reboot the in-memory
// set was empty and the first Validate re-hashed ~21k loose objects from a
// cold eMMC (>30 s), so integration_recover hit its deadline forever. The
// file lives in root-private storage chosen by the caller; it only lists
// commits whose whole closure was already hashed, the same trust as memory.
var (
	cacheMu   sync.Mutex
	cacheDir  = defaultCacheDir()
	cacheLoad sync.Map // root name -> struct{} once loaded
)

const cacheMaxBytes = 8 << 20 // ~200k commit ids

// Only root (broker, sealed workers) keeps the set, in root-private storage.
func defaultCacheDir() string {
	if os.Geteuid() != 0 {
		return ""
	}
	return filepath.Join(permitrecord.AuthorityRoot, "gitobjects-verified")
}

// UseCacheDir enables the on-disk verified-commit set under dir (0700).
func UseCacheDir(dir string) {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	cacheDir = dir
}

func cachePath(rootName string) string {
	cacheMu.Lock()
	dir := cacheDir
	cacheMu.Unlock()
	if dir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(rootName))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".commits")
}

// loadCache fills done from disk once per root; unreadable or unsafe files
// are ignored (the walk simply runs in full).
func loadCache(rootName string, done *sync.Map) {
	if _, loaded := cacheLoad.LoadOrStore(rootName, struct{}{}); loaded {
		return
	}
	path := cachePath(rootName)
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > cacheMaxBytes {
		return
	}
	s := bufio.NewScanner(io.LimitReader(f, cacheMaxBytes))
	for s.Scan() {
		if oid := s.Text(); commitPattern.MatchString(oid) {
			done.Store(oid, struct{}{})
		}
	}
}

// saveCache appends newly verified commits; failure only costs a later walk.
func saveCache(rootName string, oids []string) {
	path := cachePath(rootName)
	if path == "" || len(oids) == 0 {
		return
	}
	if os.MkdirAll(filepath.Dir(path), 0700) != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE|openNoFollow, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > cacheMaxBytes {
		return
	}
	w := bufio.NewWriter(f)
	for _, oid := range oids {
		w.WriteString(oid + "\n")
	}
	if w.Flush() == nil {
		f.Sync()
	}
}
