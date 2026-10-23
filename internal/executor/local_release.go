package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"mcpshka/internal/cievidence"
	"mcpshka/internal/releaseprep"
)

// MaxReleaseImage bounds one paired release image. 0.1.176's controller
// outgrew the old 32 MiB and could not be sealed (BUG-20261023-80).
const MaxReleaseImage = 64 << 20

const LocalReleasePurpose = "project-local-release-v1"
const LocalReleaseProfile = "local-release-v1"
const localReleasePackage = "release:paired"
const localBuildScript = "go version > /scratch/toolchain.txt\ngo build -p 2 -trimpath -buildvcs=false -o /scratch/controller ./cmd/mcpshka\ngo build -p 2 -trimpath -buildvcs=false -o /scratch/broker ./cmd/mcpshka-broker"

var localReleaseCommand = []string{"/bin/sh", "-ec", localBuildScript}

func moduleSnapshot(pkg string) bool { return pkg == moduleTestPackage || pkg == localReleasePackage }
func localReleaseCommandMatches(command []string) bool {
	return strings.Join(command, "\x00") == strings.Join(localReleaseCommand, "\x00")
}
func PrepareLocalRelease(ctx context.Context, bootstrap, repo, commit string) (Manifest, error) {
	return prepareSnapshotTest(ctx, bootstrap, repo, commit, localReleasePackage, LocalReleasePurpose, LocalReleaseProfile, append([]string(nil), localReleaseCommand...), 0)
}
func LocalReleaseIdentity(bootstrap string) (Pin, string, error) {
	if !idPattern.MatchString(bootstrap) {
		return Pin{}, "", ErrHold
	}
	p, l := snapshotIdentity(LocalReleasePurpose, bootstrap)
	return p, l, nil
}
func releaseSourcePath(name string) bool {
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
func releaseSourceDigest(base string) (string, error) {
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
			if rel == moduleDepsDir {
				return filepath.SkipDir
			}
			return nil
		}
		if !releaseSourcePath(filepath.ToSlash(rel)) {
			// docs/, README.md and the like are not release source: CI skips them too.
			return nil
		}
		info, e := d.Info()
		if e != nil || !info.Mode().IsRegular() || info.Size() > 16<<20 {
			return ErrHold
		}
		total += info.Size()
		if total > 128<<20 || len(paths) >= 20000 {
			return ErrHold
		}
		paths = append(paths, rel)
		return nil
	})
	if err != nil || len(paths) == 0 {
		return "", ErrHold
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
func localRead(path string, limit int64, owner uint32) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Uid != owner || st.Nlink != 1 || st.Size > limit {
		return nil, ErrHold
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	var after syscall.Stat_t
	if err != nil || int64(len(raw)) != st.Size || syscall.Fstat(fd, &after) != nil || st.Mtim != after.Mtim || st.Ctim != after.Ctim || st.Size != after.Size {
		return nil, ErrHold
	}
	return raw, nil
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
func sealLocalRelease(m Manifest, scratch, dest string) error {
	return collectLocalRelease(m, scratch, WorkspaceMountPath, dest, 994)
}
func collectLocalRelease(m Manifest, scratch, workspace, dest string, owner uint32) error {
	if m.Source == nil || m.Purpose != LocalReleasePurpose {
		return ErrHold
	}
	version, e := localRead(filepath.Join(scratch, "toolchain.txt"), 512, owner)
	if e != nil || !strings.HasPrefix(string(version), "go version go") {
		return ErrHold
	}
	cache, e := snapshotDigestLimited(filepath.Join(workspace, moduleDepsDir), moduleMaxFiles, moduleMaxBytes)
	if e != nil {
		return e
	}
	env := sha256.Sum256([]byte(string(version) + "\x00GOFLAGS=-mod=readonly\x00GOOS=linux\x00GOARCH=arm64\x00CGO_ENABLED=1\x00CC=gcc\x00" + cache))
	r := releaseprep.LocalReceipt{Schema: releaseprep.LocalSchema, Provider: "h96-local", Repository: cievidence.Repository, SourceSHA: m.Source.Commit, HeadSHA: m.Source.Commit, Tree: m.Source.Tree, SourceDigest: m.Source.ReleaseDigest, BuildPermit: m.Pin.PermitID, BuildEnvDigest: hex.EncodeToString(env[:])}
	if e = os.MkdirAll(filepath.Dir(dest), 0700); e != nil {
		return e
	}
	if e = os.Mkdir(dest, 0700); e != nil {
		return e
	}
	for _, name := range []string{"controller", "broker"} {
		raw, e := localRead(filepath.Join(scratch, name), MaxReleaseImage, owner)
		if e != nil || len(raw) < 64 {
			return ErrHold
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
func successfulLocalPermit(ctx context.Context, id string) (Manifest, error) {
	c, m, e := OpenPermit(id)
	if e != nil {
		return m, e
	}
	s, e := c.Inspect(ctx, m.Pin)
	if e != nil || s.State != "FENCED" || s.Result == nil || s.Result.State != "SUCCEEDED" || s.Result.ExitCode != 0 || s.Result.WaitFailed || m.Source == nil {
		return m, ErrHold
	}
	return m, nil
}

// LocalReleaseReceipt independently binds two fenced sealed permits. A build
// cannot serve as test evidence, and GitHub evidence cannot masquerade as GitVerse.
func LocalReleaseReceipt(ctx context.Context, build, test string) (releaseprep.LocalReceipt, error) {
	var r releaseprep.LocalReceipt
	m, e := successfulLocalPermit(ctx, build)
	if e != nil || m.Purpose != LocalReleasePurpose {
		return r, ErrHold
	}
	t, e := successfulLocalPermit(ctx, test)
	if e != nil || t.Source.Repo != m.Source.Repo || t.Source.Commit != m.Source.Commit {
		return r, ErrHold
	}
	raw, e := localRead(filepath.Join(AuthorityRoot, "release-artifacts", build, "receipt.json"), 8192, 0)
	if e != nil || json.Unmarshal(raw, &r) != nil || r.BuildPermit != build || r.SourceSHA != m.Source.Commit || r.Tree != m.Source.Tree || r.SourceDigest != m.Source.ReleaseDigest {
		return r, ErrHold
	}
	r.TestEvidence = releaseprep.TestEvidence{ID: test, Tree: r.Tree, Conclusion: "success"}
	switch t.Purpose {
	case ModuleTestPurpose:
		r.TestEvidence.Kind = "module"
		r.TestEvidence.Suites = map[string]string{"module": "success"}
	case CIEvidencePurpose:
		base := filepath.Join(AuthorityRoot, "workspaces", test)
		digest, e := snapshotDigestLimited(base, 2, ciEvidenceMaxBytes)
		if e != nil || digest != t.Source.Digest {
			return r, ErrHold
		}
		raw, e := localRead(filepath.Join(base, ciEvidenceFile), ciEvidenceMaxBytes, 0)
		var ev cievidence.Evidence
		if e != nil || json.Unmarshal(raw, &ev) != nil || ev.Provider != cievidence.GitVerseProvider || ev.Verify(r.SourceSHA, r.Tree) != nil {
			return r, ErrHold
		}
		r.TestEvidence.Kind = "gitverse"
		r.TestEvidence.Suites = ev.Checks
	default:
		return r, ErrHold
	}
	raw, _ = json.Marshal(r)
	return releaseprep.ParseLocalReceipt(raw)
}
func LocalReleaseRead(ctx context.Context, permit, name string, offset int64) ([]byte, bool, error) {
	if name != "controller" && name != "broker" || offset < 0 || offset > MaxReleaseImage {
		return nil, false, ErrHold
	}
	m, e := successfulLocalPermit(ctx, permit)
	if e != nil || m.Purpose != LocalReleasePurpose {
		return nil, false, ErrHold
	}
	path := filepath.Join(AuthorityRoot, "release-artifacts", permit, name)
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if e != nil {
		return nil, false, e
	}
	f := os.NewFile(uintptr(fd), name)
	defer f.Close()
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Uid != 0 || st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Mode&0777 != 0400 || st.Nlink != 1 || st.Size > MaxReleaseImage || offset > st.Size {
		return nil, false, ErrHold
	}
	raw := make([]byte, min(int64(32768), st.Size-offset))
	n, e := f.ReadAt(raw, offset)
	if e != nil && e != io.EOF {
		return nil, false, fmt.Errorf("release read: %w", e)
	}
	return raw[:n], offset+int64(n) == st.Size, nil
}

// The same scratch admission excludes concurrent module tests. The tighter
// local-release ceiling is 1.5 load per logical CPU, including host services.
func LocalReleaseAdmission(permit string) error {
	if err := ModuleLaunchAdmission(permit); err != nil {
		return err
	}
	raw, err := os.ReadFile("/proc/loadavg")
	if err != nil {
		return ErrHold
	}
	fields := strings.Fields(string(raw))
	if len(fields) == 0 {
		return ErrHold
	}
	load, err := strconv.ParseFloat(fields[0], 64)
	if err != nil || load > 1.5*float64(runtime.NumCPU()) {
		return errModuleBusy
	}
	return nil
}
