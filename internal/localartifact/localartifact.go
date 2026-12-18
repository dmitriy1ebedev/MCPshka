// Package localartifact records the owner's admission of one sealed H96 build
// for a commit, so project_release can install it when an external-only CI
// profile has no verified CI artifact (MCP-381).
//
// It stores only provenance: the bytes stay in the sealed project_pipeline
// export store, keyed by commit, and Resolve re-verifies them against both the
// admission and the pipeline manifest. A host binary can never enter this path:
// only the sealed package export of that exact HEAD is resolvable, its SHA-256
// must equal the admitted one, and its tree must equal the admitted tree.
package localartifact

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/pipeline"
	"mcpshka/internal/pipelineartifact"
	"mcpshka/internal/projectci"
	"mcpshka/internal/projectprofile"
)

const Schema = "mcpshka.local-artifact/v1"

// Base is the private admission store; a variable for tests.
var Base = "/var/lib/mcpshka/local-artifacts"

var sha = regexp.MustCompile(`^[a-f0-9]{40}$`)
var digest = regexp.MustCompile(`^[a-f0-9]{64}$`)

// Artifact is one sealed file of the admitted build.
type Artifact struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Bytes  int64  `json:"bytes"`
}

// Manifest is the root-owned admission of one local ARM64 fallback build.
type Manifest struct {
	Schema      string     `json:"schema"`
	Root        string     `json:"root"`
	Commit      string     `json:"commit"`
	Tree        string     `json:"tree"`
	Arch        string     `json:"arch"`
	JobID       string     `json:"job_id"`
	RequestedBy string     `json:"requested_by"`
	CreatedAt   time.Time  `json:"created_at"`
	Artifacts   []Artifact `json:"artifacts"`
}

// canonical resolves the repository identity a root belongs to; tests pin it.
var canonical = projectci.RepoName

func directory(root, commit string) (string, error) {
	if _, err := canonical(root); err != nil || filepath.Clean(root) != root || !sha.MatchString(commit) {
		return "", errors.New("invalid local artifact scope")
	}
	return filepath.Join(Base, filepath.Base(root), commit), nil
}

// Record admits the sealed package artifacts of one commit as the H96 fallback
// the owner requested. It never copies or inspects build bytes; Resolve does
// that against the pipeline export and the recorded SHA-256.
func Record(root, commit, tree, jobID, requestedBy string, artifacts []pipelineartifact.Artifact) error {
	dir, err := directory(root, commit)
	if err != nil {
		return err
	}
	if !sha.MatchString(tree) {
		return errors.New("invalid local artifact tree")
	}
	if jobID == "" || len(jobID) > 64 || strings.ContainsAny(jobID, "\x00\r\n") {
		return errors.New("local artifact needs the sealed build job")
	}
	if requestedBy == "" || len(requestedBy) > 128 || strings.ContainsAny(requestedBy, "\x00\r\n") {
		return errors.New("local artifact needs the requesting principal")
	}
	if len(artifacts) == 0 || len(artifacts) > 16 {
		return errors.New("local artifact needs 1..16 sealed files")
	}
	m := Manifest{Schema: Schema, Root: root, Commit: commit, Tree: tree, Arch: runtime.GOARCH, JobID: jobID, RequestedBy: requestedBy, CreatedAt: time.Now().UTC()}
	paths := make([]string, 0, len(artifacts))
	for _, a := range artifacts {
		if a.Bytes <= 0 || a.Bytes > pipelineartifact.MaxArtifact || !digest.MatchString(a.SHA256) {
			return errors.New("invalid local artifact file")
		}
		paths = append(paths, a.Path)
		m.Artifacts = append(m.Artifacts, Artifact{Path: a.Path, SHA256: a.SHA256, Bytes: a.Bytes})
	}
	if err = projectprofile.ValidateArtifacts(paths); err != nil {
		return err
	}
	raw, err := json.Marshal(m)
	if err != nil || len(raw) > 64<<10 {
		return errors.New("local artifact manifest too large")
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		return errors.New("local artifact store alias rejected")
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(dir, &fs) != nil || fs.Bavail*uint64(fs.Bsize) < max(uint64(3<<30), fs.Blocks*uint64(fs.Bsize)/10)+uint64(len(raw))+(64<<20) {
		return errors.New("local artifact disk reserve unavailable")
	}
	return atomic(filepath.Join(dir, "manifest.json"), raw)
}

func atomic(path string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".admit-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(raw)
	if err == nil {
		err = f.Sync()
	}
	ce := f.Close()
	if err != nil {
		return err
	}
	if ce != nil {
		return ce
	}
	return os.Rename(f.Name(), path)
}

// Resolve returns the sealed package file admitted for this commit and rel,
// after re-verifying both the admission and the pipeline export.
func Resolve(root, commit, rel string) (string, string, error) {
	dir, err := directory(root, commit)
	if err != nil {
		return "", "", err
	}
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		return "", "", errors.New("admitted local artifact unavailable")
	}
	path := filepath.Join(dir, "manifest.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return "", "", errors.New("admitted local artifact unavailable")
	}
	raw, err := os.ReadFile(path)
	var m Manifest
	if err != nil || json.Unmarshal(raw, &m) != nil || m.Schema != Schema || m.Root != root || m.Commit != commit || !sha.MatchString(m.Tree) || m.JobID == "" {
		return "", "", errors.New("admitted local artifact source mismatch")
	}
	if m.Arch != runtime.GOARCH {
		return "", "", errors.New("admitted local artifact was built for " + m.Arch + ", not " + runtime.GOARCH)
	}
	var want *Artifact
	for i, a := range m.Artifacts {
		if a.Path == rel {
			want = &m.Artifacts[i]
			break
		}
	}
	if want == nil || !digest.MatchString(want.SHA256) || want.Bytes <= 0 || want.Bytes > pipelineartifact.MaxArtifact {
		return "", "", errors.New("admitted local artifact source mismatch")
	}
	file, built, err := pipeline.PackagedArtifact(pipeline.Exports, root, commit, rel)
	if err != nil {
		return "", "", err
	}
	if built.Tree != m.Tree {
		return "", "", errors.New("admitted local artifact tree changed")
	}
	for _, a := range built.Artifacts {
		if a.Path == rel {
			if a.SHA256 != want.SHA256 || a.Bytes != want.Bytes {
				return "", "", errors.New("admitted local artifact changed; SHA-256 mismatch")
			}
			return file, want.SHA256, nil
		}
	}
	return "", "", errors.New("admitted local artifact lost its sealed file")
}
