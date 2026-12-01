package releaseprep

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mcpshka/internal/failure"
)

const MaxLocalImage = 64 << 20

func ReleaseSourcePath(name string) bool {
	if filepath.Clean(name) != name || filepath.IsAbs(name) || strings.Contains(name, "\\") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".." || part == ".git" {
			return false
		}
	}
	if name == "go.mod" || name == "go.sum" || name == "Makefile" {
		return true
	}
	for _, prefix := range []string{"cmd/", "internal/", "packaging/", "skills/", ".github/workflows/", ".gitverse/workflows/"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// Same framing and paths as packaging/cloud/source_digest.py, over the sealed
// committed bytes. Dependencies have a separate environment digest.
func ReleaseSourceDigest(base, depsDir string) (string, error) {
	paths := []string{}
	var total int64
	err := filepath.WalkDir(base, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, e := filepath.Rel(base, p)
		if e != nil {
			return e
		}
		if d.IsDir() {
			if rel == depsDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !ReleaseSourcePath(filepath.ToSlash(rel)) {
			// docs/, README.md and the like are not release source: CI skips them too.
			return nil
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
			return failure.Hold(failure.PolicyDenied, "RELEASE_SOURCE_UNSAFE", "release.releaseSourceDigest", "release source file unavailable or unsafe", e)
		}
		total += info.Size()
		if total > 128<<20 || len(paths) >= 20000 {
			return failure.Hold(failure.PolicyDenied, "RELEASE_SOURCE_LIMIT", "release.releaseSourceDigest", "release source limit exceeded", nil)
		}
		paths = append(paths, rel)
		return nil
	})
	if err != nil || len(paths) == 0 {
		return "", failure.Hold(failure.EvidenceMissing, "RELEASE_SOURCE_MISSING", "release.releaseSourceDigest", "release source unavailable or empty", err)
	}
	sort.Strings(paths)
	h := sha256.New()
	h.Write([]byte("mcpshka-release-source/v1\x00"))
	for _, p := range paths {
		raw, e := os.ReadFile(filepath.Join(base, p))
		if e != nil {
			return "", e
		}
		part := sha256.Sum256(raw)
		h.Write([]byte(filepath.ToSlash(p) + "\x00"))
		h.Write(part[:])
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
func localWrite(path string, raw []byte) error {
	f, e := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0400)
	if e != nil {
		return e
	}
	_, e = f.Write(raw)
	if e == nil {
		e = f.Sync()
	}
	if ce := f.Close(); e == nil {
		e = ce
	}
	return e
}
func CollectLocalBuild(r LocalReceipt, scratch, dest, modules string, owner uint32) error {
	version, e := ReadLocalFile(filepath.Join(scratch, "toolchain.txt"), 512, owner)
	if e != nil || !strings.HasPrefix(string(version), "go version go") {
		return failure.Hold(failure.EvidenceMissing, "TOOLCHAIN_EVIDENCE_INVALID", "release.collectLocalRelease", "toolchain evidence missing or invalid", e)
	}
	if !digest(modules, 64) {
		return failure.Hold(failure.EvidenceMissing, "RELEASE_MODULES_UNVERIFIED", "release.collectLocalRelease", "verified module cache digest missing", nil)
	}
	env := sha256.Sum256([]byte(string(version) + "\x00GOFLAGS=-mod=readonly\x00GOOS=linux\x00GOARCH=arm64\x00CGO_ENABLED=1\x00CC=gcc\x00" + modules))
	r.BuildEnvDigest = hex.EncodeToString(env[:])
	if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
		return e
	}
	if e = os.Mkdir(dest, 0700); e != nil {
		return e
	}
	for _, name := range []string{"controller", "broker"} {
		raw, e := ReadLocalFile(filepath.Join(scratch, name), MaxLocalImage, owner)
		if e != nil || len(raw) < 64 {
			return failure.Hold(failure.EvidenceMissing, "RELEASE_IMAGE_MISSING", "release.collectLocalRelease", "paired release image missing or too short", e)
		}
		if e = localWrite(filepath.Join(dest, name), raw); e != nil {
			return e
		}
		hash := sha256.Sum256(raw)
		if name == "controller" {
			r.BinarySHA = hex.EncodeToString(hash[:])
		} else {
			r.BrokerSHA = hex.EncodeToString(hash[:])
		}
	}
	raw, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return localWrite(filepath.Join(dest, "receipt.json"), raw)
}
