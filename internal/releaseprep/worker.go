// Package releaseprep stages fixed, digest-pinned artifacts without evaluating code.
package releaseprep

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

const Command = "/usr/local/bin/mcpshka"
const maxArchive = 64 << 20 // = executor.MaxReleaseImage (BUG-20261023-80)

var versionPattern = regexp.MustCompile(`^0\.[0-9]{1,3}\.[0-9]{1,6}$`)
var errInvalid = errors.New("release artifact validation failed; reconcile original job and candidate before retry")

func invalid(reason string) error {
	return fmt.Errorf("%w: %s", errInvalid, reason)
}

type request struct {
	Version        string  `json:"version"`
	CurrentVersion string  `json:"current_version"`
	SourceDigest   string  `json:"source_digest"`
	Receipt        receipt `json:"receipt"`
}
type receipt struct {
	Schema       string            `json:"schema"`
	Provider     string            `json:"provider"`
	Repository   string            `json:"repository"`
	RunID        int64             `json:"run_id"`
	SourceSHA    string            `json:"source_sha"`
	HeadSHA      string            `json:"head_sha"`
	Tree         string            `json:"tree"`
	SourceDigest string            `json:"source_digest"`
	Conclusion   string            `json:"conclusion"`
	Suites       map[string]string `json:"suites"`
	ArtifactID   int64             `json:"artifact_id"`
	ArchiveSHA   string            `json:"artifact_archive_sha256"`
	BinarySHA    string            `json:"binary_sha256,omitempty"`
	BrokerSHA    string            `json:"broker_binary_sha256,omitempty"`
}
type identity struct {
	Schema       string `json:"schema"`
	SourceDigest string `json:"source_digest"`
	FileCount    int64  `json:"file_count"`
	TotalBytes   int64  `json:"total_bytes"`
}
type environment struct {
	repo, controller, broker, guarded, gate string
	owner                                   uint32
}

func production() environment {
	return environment{"/root/repos/mcpshka", Command, "/usr/local/libexec/mcpshka-broker", "/usr/local/libexec/mcpshka-self-deploy-guarded", "/usr/local/libexec/mcpshka-self-deploy", 0}
}
func sum(raw []byte) string { s := sha256.Sum256(raw); return hex.EncodeToString(s[:]) }
func digest(s string, n int) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(s) == n && hex.EncodeToString(b) == s
}

// Strict JSON rejects duplicate fields at every object before typed decoding.
func exactFields(raw []byte, required, optional string) (map[string]json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, invalid("expected JSON object")
	}
	allowed := map[string]bool{}
	for _, name := range strings.Fields(required) {
		allowed[name] = true
		if _, ok := fields[name]; !ok {
			return nil, invalid("missing required field: " + name)
		}
	}
	for _, name := range strings.Fields(optional) {
		allowed[name] = true
	}
	for name := range fields {
		if !allowed[name] {
			return nil, invalid("unexpected JSON field")
		}
	}
	return fields, nil
}
func strict(raw []byte, out any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var value func(int) error
	value = func(depth int) error {
		if depth > 4 {
			return invalid("JSON nesting exceeds depth limit")
		}
		token, e := d.Token()
		if e != nil {
			return invalid("invalid JSON token")
		}
		if delim, ok := token.(json.Delim); ok {
			if delim != '{' {
				return invalid("JSON arrays are not allowed")
			}
			seen := map[string]bool{}
			for d.More() {
				k, e := d.Token()
				name, ok := k.(string)
				if e != nil || !ok || seen[name] {
					return invalid("invalid or duplicate JSON key")
				}
				seen[name] = true
				if e = value(depth + 1); e != nil {
					return e
				}
			}
			end, e := d.Token()
			if e != nil || end != json.Delim('}') {
				return invalid("invalid JSON object terminator")
			}
		}
		return nil
	}
	if value(0) != nil {
		return invalid("invalid JSON structure")
	}
	if _, e := d.Token(); e != io.EOF {
		return invalid("trailing data after JSON object")
	}
	switch out.(type) {
	case *request:
		fields, e := exactFields(raw, "version current_version source_digest receipt", "")
		if e != nil {
			return e
		}
		ci, e := exactFields(fields["receipt"], "schema provider repository run_id source_sha head_sha tree source_digest conclusion suites artifact_id artifact_archive_sha256", "binary_sha256 broker_binary_sha256")
		if e != nil {
			return e
		}
		for _, name := range []string{"binary_sha256", "broker_binary_sha256"} {
			if v, ok := ci[name]; ok {
				var s string
				if json.Unmarshal(v, &s) != nil || !digest(s, 64) {
					return invalid("invalid " + name + " digest")
				}
			}
		}
	case *LocalRequest:
		if _, e := exactFields(raw, "source version current_version source_digest build_permit launch_id test_permit", ""); e != nil {
			return e
		}
	case *LocalReceipt:
		fields, e := exactFields(raw, "schema provider repository source_sha head_sha tree source_digest build_permit build_env_digest binary_sha256 broker_binary_sha256 test_evidence", "kind card card_version store_id")
		if e != nil {
			return e
		}
		if _, e = exactFields(fields["test_evidence"], "kind id tree conclusion suites", ""); e != nil {
			return e
		}
	case *identity:
		if _, e := exactFields(raw, "schema source_digest file_count total_bytes", ""); e != nil {
			return e
		}
	default:
		return invalid("unsupported JSON validation target")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil {
		return invalid("JSON fields do not match expected types or schema")
	}
	return nil
}

func sameFile(a, b os.FileInfo) bool {
	x, ok := a.Sys().(*syscall.Stat_t)
	y, other := b.Sys().(*syscall.Stat_t)
	return ok && other && os.SameFile(a, b) && a.Size() == b.Size() && a.Mode() == b.Mode() && a.ModTime() == b.ModTime() && x.Ctim == y.Ctim && x.Uid == y.Uid && x.Nlink == y.Nlink
}
func hashRegular(path string, limit int64, owner uint32) (string, error) {
	h := sha256.New()
	err := scanRegular(path, limit, owner, false, func(r io.Reader) error { _, e := io.CopyBuffer(h, r, make([]byte, 65536)); return e })
	return hex.EncodeToString(h.Sum(nil)), err
}
func scanRegular(path string, limit int64, owner uint32, private bool, consume func(io.Reader) error) error {
	fd, e := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if e != nil {
		return invalid("cannot open artifact input file")
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	before, e := f.Stat()
	if e != nil {
		return invalid("cannot stat artifact input file")
	}
	s, ok := before.Sys().(*syscall.Stat_t)
	if !ok || !before.Mode().IsRegular() || s.Nlink != 1 || s.Uid != owner || before.Mode().Perm()&0022 != 0 || private && before.Mode().Perm()&0077 != 0 || before.Size() <= 0 || before.Size() > limit {
		return invalid("invalid input file type, link count, ownership, permissions, or size")
	}
	reader := &io.LimitedReader{R: f, N: limit + 1}
	if e := consume(reader); e != nil {
		return invalid("cannot read artifact input file")
	}
	after, e := f.Stat()
	named, nerr := os.Lstat(path)
	if e != nil || nerr != nil || !sameFile(before, after) || !sameFile(after, named) || limit+1-reader.N != before.Size() {
		return invalid("artifact input file changed or read size mismatch")
	}
	return nil
}
func writeVerified(root *os.Root, name string, raw []byte, mode os.FileMode) error {
	e := writeVerifiedOnce(root, name, raw, mode)
	if errors.Is(e, errStaleStaging) {
		// A leftover of an earlier attempt at the same version (another build,
		// a root-owned plan): set it aside, never overwrite it in place, and
		// stage afresh (0.27.0 R-3; 07.12 it stopped 0.26.0 for hours).
		if root.Rename(name, fmt.Sprintf("%s.stale-%d", name, time.Now().UnixNano())) != nil {
			return invalid("stale staging file could not be set aside")
		}
		e = writeVerifiedOnce(root, name, raw, mode)
	}
	return e
}

// errStaleStaging marks a private regular leftover whose bytes, owner or
// mode differ: safe to rename aside, unlike links, which stay refused.
var errStaleStaging = errors.New("stale staging file")

func writeVerifiedOnce(root *os.Root, name string, raw []byte, mode os.FileMode) error {
	if filepath.Base(name) != name {
		return invalid("invalid staging filename")
	}
	f, e := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0600)
	if errors.Is(e, os.ErrExist) {
		f, e = root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if errors.Is(e, os.ErrPermission) {
			// Unreadable leftover (root-owned plan of an earlier attempt).
			if st, le := root.Lstat(name); le == nil && st.Mode().IsRegular() {
				if s, ok := st.Sys().(*syscall.Stat_t); ok && s.Nlink == 1 {
					return errStaleStaging
				}
			}
		}
		if e != nil {
			return invalid("cannot open existing staging file")
		}
		defer f.Close()
		before, e := f.Stat()
		if e != nil {
			return invalid("cannot stat existing staging file")
		}
		s, ok := before.Sys().(*syscall.Stat_t)
		if !ok || !before.Mode().IsRegular() || s.Nlink != 1 {
			return invalid("invalid staging file type or link count")
		}
		if s.Uid != uint32(os.Geteuid()) || before.Mode().Perm()&0077 != 0 || before.Size() != int64(len(raw)) {
			return errStaleStaging
		}
		data, e := io.ReadAll(io.LimitReader(f, int64(len(raw))+1))
		after, aerr := f.Stat()
		named, nerr := root.Lstat(name)
		if e != nil || aerr != nil || nerr != nil || !sameFile(before, after) || !sameFile(after, named) {
			return invalid("existing staging file changed while read")
		}
		if !bytes.Equal(data, raw) {
			return errStaleStaging
		}
		return f.Chmod(mode)
	}
	if e != nil {
		return invalid("cannot create staging file")
	}
	_, e = f.Write(raw)
	if e == nil {
		e = f.Sync()
	}
	if e == nil {
		e = f.Chmod(mode)
	}
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		return invalid("cannot write, sync, or close staging file")
	}
	return nil
}
func canonical(v any) []byte { raw, _ := json.Marshal(v); return raw }

var artifactStatfs = syscall.Statfs

func stage(image, broker []byte, id identity, r request, env environment, receiptRaw []byte) (map[string]any, error) {
	var disk syscall.Statfs_t
	if artifactStatfs(env.repo, &disk) != nil || uint64(disk.Bavail)*uint64(disk.Bsize) < max(uint64(3<<30), uint64(disk.Blocks)*uint64(disk.Bsize)/10)+(96<<20) {
		return nil, errors.New("release artifact disk reserve insufficient")
	}
	c := r.Receipt
	hashes := map[string]string{}
	for name, path := range map[string]string{"current_sha256": env.controller, "helper_sha256": env.guarded, "current_broker_sha256": env.broker, "current_gate_sha256": env.gate} {
		if broker == nil && name == "current_broker_sha256" {
			continue
		}
		v, e := hashRegular(path, 128<<20, env.owner)
		if e != nil {
			return nil, e
		}
		hashes[name] = v
	}
	plan := map[string]any{"schema": "mcpshka.release-plan/v1", "version": r.Version, "current_version": r.CurrentVersion, "source_digest": r.SourceDigest, "source_tree": c.Tree, "ci_run": c.RunID, "candidate_sha256": c.BinarySHA, "current_sha256": hashes["current_sha256"], "helper_sha256": hashes["helper_sha256"], "ci_receipt_sha256": sum(receiptRaw)}
	if broker != nil {
		plan["schema"] = "mcpshka.release-plan/v2"
		plan["broker_sha256"] = c.BrokerSHA
		plan["current_broker_sha256"] = hashes["current_broker_sha256"]
	}
	planRaw := canonical(plan)
	binRoot := filepath.Join(env.repo, "bin")
	real, e := filepath.EvalSymlinks(binRoot)
	if e != nil || real != binRoot {
		return nil, invalid("cannot resolve staging directory or path contains symlinks")
	}
	staging, e := os.OpenRoot(binRoot)
	if e != nil {
		return nil, invalid("cannot open staging directory root")
	}
	defer staging.Close()
	write := func(path string, data []byte, mode os.FileMode) error {
		return writeVerified(staging, filepath.Base(path), data, mode)
	}
	candidate := filepath.Join(env.repo, "bin", "mcpshka-"+r.Version+"."+c.BinarySHA[:12]+".candidate")
	if e = write(candidate, image, 0700); e != nil {
		return nil, e
	}
	if e = write(candidate+".ci-receipt.json", receiptRaw, 0600); e != nil {
		return nil, e
	}
	if e = write(candidate+".release-plan.json", planRaw, 0600); e != nil {
		return nil, e
	}
	if broker != nil {
		brokerPath := filepath.Join(env.repo, "bin", "mcpshka-broker-"+r.Version+"."+c.BrokerSHA[:12]+".candidate")
		if e = write(brokerPath, broker, 0700); e != nil {
			return nil, e
		}
		helpers := map[string]string{}
		for name, file := range map[string]string{"helper_sha256": "coordinated-upgrade.py", "gate_sha256": "release-gate.py", "guarded_helper_sha256": "self-deploy.sh"} {
			v, e := hashRegular(filepath.Join(env.repo, "packaging", "native", file), 65536, uint32(os.Geteuid()))
			if e != nil {
				return nil, e
			}
			helpers[name] = v
		}
		paired := map[string]any{"schema": "mcpshka.coordinated-upgrade/v1", "operation_id": sum([]byte(c.SourceSHA + c.ArchiveSHA))[:32], "version": r.Version, "current_version": r.CurrentVersion, "ci_run": c.RunID, "source_tree": c.Tree, "controller_sha256": c.BinarySHA, "broker_sha256": c.BrokerSHA, "current_controller_sha256": hashes["current_sha256"], "current_broker_sha256": hashes["current_broker_sha256"], "current_gate_sha256": hashes["current_gate_sha256"], "current_guarded_sha256": hashes["helper_sha256"], "controller_candidate": candidate, "broker_candidate": brokerPath}
		for k, v := range helpers {
			paired[k] = v
		}
		if e = write(filepath.Join(env.repo, "bin", "mcpshka-coordinated-release-"+r.Version+".json"), canonical(paired), 0600); e != nil {
			return nil, e
		}
	}
	directory, e := staging.Open(".")
	if e != nil {
		return nil, invalid("cannot open staging directory for sync")
	}
	e = directory.Sync()
	directory.Close()
	if e != nil {
		return nil, invalid("cannot sync staging directory")
	}
	return map[string]any{"schema": "mcpshka.release-prepared/v1", "candidate": candidate, "plan_sha256": sum(planRaw), "binary_sha256": c.BinarySHA, "version": r.Version, "source_identity": id, "trust": "UNTRUSTED", "deploy_authorized": false}, nil
}
