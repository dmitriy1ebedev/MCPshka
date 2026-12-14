package localartifact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/pipeline"
	"mcpshka/internal/pipelineartifact"
)

const rel = "out/distributed/lane-go"

// export fabricates the sealed package export project_pipeline would leave for
// one clean commit and returns its manifest and artifact bytes.
func export(t *testing.T, repo, head, tree string) (pipeline.PipelineManifest, []byte) {
	t.Helper()
	payload := []byte("lane arm64 binary")
	sum := sha256.Sum256(payload)
	digest := strings.Repeat("c", 64)
	raw, err := json.Marshal([]string{repo, head, tree, digest, "package"})
	if err != nil {
		t.Fatal(err)
	}
	id := sha256.Sum256(raw)
	dir := filepath.Join(pipeline.Exports, hex.EncodeToString(id[:]))
	if err = os.MkdirAll(filepath.Dir(filepath.Join(dir, rel)), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, rel), payload, 0700); err != nil {
		t.Fatal(err)
	}
	m := pipeline.PipelineManifest{Schema: "mcpshka.pipeline/v1", Project: repo, HEAD: head, Tree: tree, ProfileDigest: digest, Stage: "package",
		StartedAt: time.Now().Add(-time.Minute).UTC(), FinishedAt: time.Now().UTC(), JobID: "job-381", State: "PASS",
		Artifacts: []pipelineartifact.Artifact{{Path: rel, SHA256: hex.EncodeToString(sum[:]), Bytes: int64(len(payload))}}}
	m.ManifestPath = filepath.Join(dir, "manifest.json")
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(m.ManifestPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	return m, payload
}

func fixture(t *testing.T) (string, pipeline.PipelineManifest, []byte) {
	t.Helper()
	base := t.TempDir()
	oldExports, oldBase, oldCanonical := pipeline.Exports, Base, canonical
	pipeline.Exports = filepath.Join(base, "pipeline")
	Base = filepath.Join(base, "local-artifacts")
	canonical = func(root string) (string, error) { return filepath.Base(root), nil }
	t.Cleanup(func() { pipeline.Exports, Base, canonical = oldExports, oldBase, oldCanonical })
	repo := filepath.Join(base, "repos", "lane")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	m, payload := export(t, repo, strings.Repeat("a", 40), strings.Repeat("b", 40))
	return repo, m, payload
}

func admit(m pipeline.PipelineManifest) error {
	return Record(m.Project, m.HEAD, m.Tree, m.JobID, "owner@example", m.Artifacts)
}

func TestAdmissionResolvesOnlySealedCommitExport(t *testing.T) {
	repo, m, payload := fixture(t)
	if err := admit(m); err != nil {
		t.Fatal(err)
	}
	file, digest, err := Resolve(repo, m.HEAD, rel)
	if err != nil || digest != m.Artifacts[0].SHA256 {
		t.Fatal(file, digest, err)
	}
	if got, err := os.ReadFile(file); err != nil || string(got) != string(payload) {
		t.Fatal("resolved bytes differ", err)
	}
	if _, _, err = Resolve(repo, strings.Repeat("d", 40), rel); err == nil {
		t.Fatal("wrong commit resolved")
	}
	if _, _, err = Resolve(repo, m.HEAD, "out/distributed/other"); err == nil {
		t.Fatal("unadmitted path resolved")
	}
}

func TestAdmissionRefusesUnrequestedOrForeignArtifact(t *testing.T) {
	repo, m, _ := fixture(t)
	if _, _, err := Resolve(repo, m.HEAD, rel); err == nil {
		t.Fatal("resolved without admission")
	}
	if err := Record(repo, m.HEAD, strings.Repeat("e", 40), m.JobID, "owner@example", m.Artifacts); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Resolve(repo, m.HEAD, rel); err == nil {
		t.Fatal("resolved a different tree")
	}
	if err := Record(repo, m.HEAD, m.Tree, "", "owner@example", m.Artifacts); err == nil {
		t.Fatal("admitted without sealed job")
	}
	if err := Record(repo, m.HEAD+"x", m.Tree, m.JobID, "owner@example", m.Artifacts); err == nil {
		t.Fatal("admitted invalid commit")
	}
	bad := []pipelineartifact.Artifact{{Path: "../lane-go", SHA256: m.Artifacts[0].SHA256, Bytes: m.Artifacts[0].Bytes}}
	if err := Record(repo, m.HEAD, m.Tree, m.JobID, "owner@example", bad); err == nil {
		t.Fatal("admitted traversal path")
	}
}

var foreignArch = func() string {
	if runtime.GOARCH == "amd64" {
		return "arm64"
	}
	return "amd64"
}()

func TestAdmissionRefusesTamperAndForeignArch(t *testing.T) {
	repo, m, _ := fixture(t)
	if err := admit(m); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(m.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var amd64 pipeline.PipelineManifest
	if err = json.Unmarshal(body, &amd64); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(m.ManifestPath), rel), []byte("host-built"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, _, err = Resolve(repo, m.HEAD, rel); err == nil {
		t.Fatal("tampered export resolved")
	}
	if err = os.WriteFile(filepath.Join(filepath.Dir(m.ManifestPath), rel), []byte("lane arm64 binary"), 0700); err != nil {
		t.Fatal(err)
	}
	am := Manifest{Schema: Schema, Root: repo, Commit: m.HEAD, Tree: m.Tree, Arch: foreignArch, JobID: m.JobID, RequestedBy: "owner@example", CreatedAt: time.Now().UTC(), Artifacts: []Artifact{{Path: rel, SHA256: m.Artifacts[0].SHA256, Bytes: m.Artifacts[0].Bytes}}}
	raw, err := json.Marshal(am)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(Base, filepath.Base(repo), m.HEAD)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = Resolve(repo, m.HEAD, rel); err == nil || !strings.Contains(err.Error(), foreignArch) {
		t.Fatal("foreign arch resolved", err)
	}
}
