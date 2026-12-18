package projectrelease

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/ciartifact"
	"mcpshka/internal/distributedci"
	"mcpshka/internal/localartifact"
	"mcpshka/internal/pipeline"
	"mcpshka/internal/pipelineartifact"
)

func TestStepExpandsOnlyRecipeArtifactReferences(t *testing.T) {
	var argv []string
	w := fakeWorker(t, true, func(_ Step, a []string) ([]byte, error) { argv = a; return nil, nil })
	s := Step{Name: "install", Argv: []string{"/usr/bin/true", "{captured}", "{version}"}}
	_, err := w.step(context.Background(), s, map[string]string{"captured": "{artifact:out/untrusted}", "version": "1.6.0"}, nil)
	if err != nil || len(argv) != 3 || argv[1] != "{artifact:out/untrusted}" || argv[2] != "1.6.0" {
		t.Fatalf("argv=%q err=%v", argv, err)
	}
}

func TestBrokerArgsCarryArtifactMode(t *testing.T) {
	in := Input{SessionID: "session", Path: "/root/repos/kopilka", Commit: strings.Repeat("a", 40), Version: "1.0.0"}
	if args, err := in.BrokerArgs("o"); err != nil || len(args) != 7 || args[6] != "ci" {
		t.Fatalf("ci mode: %q %v", args, err)
	}
	in.LocalArtifact = true
	if args, err := in.BrokerArgs("o"); err != nil || len(args) != 7 || args[6] != "local" {
		t.Fatalf("local mode: %q %v", args, err)
	}
	if _, err := Start(context.Background(), []string{"project-release", "s", "o", "lane", strings.Repeat("a", 40), "1.0.0"}); err == nil {
		t.Fatal("mode-less release accepted")
	}
}

// TestAdmittedLocalArtifactFillsAbsentCIStore covers MCP-381: with the CI
// artifact store empty, only the owner's admitted sealed export is accepted.
func TestAdmittedLocalArtifactFillsAbsentCIStore(t *testing.T) {
	oldCI, oldLocal, oldExports := ciartifact.Base, localartifact.Base, pipeline.Exports
	ciartifact.Base, localartifact.Base, pipeline.Exports = t.TempDir(), t.TempDir(), t.TempDir()
	t.Cleanup(func() { ciartifact.Base, localartifact.Base, pipeline.Exports = oldCI, oldLocal, oldExports })
	root := "/root/repos/lane"
	head, tree := strings.Repeat("a", 40), strings.Repeat("b", 40)
	payload := []byte("sealed lane arm64")
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:])
	raw, _ := json.Marshal([]string{root, head, tree, strings.Repeat("c", 64), "package"})
	id := sha256.Sum256(raw)
	dir := filepath.Join(pipeline.Exports, hex.EncodeToString(id[:]))
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, "out/distributed/lane-go")), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "out/distributed/lane-go"), payload, 0700); err != nil {
		t.Fatal(err)
	}
	a := pipelineartifact.Artifact{Path: "out/distributed/lane-go", SHA256: digest, Bytes: int64(len(payload))}
	m := pipeline.PipelineManifest{Schema: "mcpshka.pipeline/v1", Project: root, HEAD: head, Tree: tree, ProfileDigest: strings.Repeat("c", 64), Stage: "package",
		StartedAt: time.Now().Add(-time.Minute).UTC(), FinishedAt: time.Now().UTC(), JobID: "job-381", State: "PASS", Artifacts: []pipelineartifact.Artifact{a}, ManifestPath: filepath.Join(dir, "manifest.json")}
	body, _ := json.Marshal(m)
	if err := os.WriteFile(m.ManifestPath, body, 0600); err != nil {
		t.Fatal(err)
	}
	if err := localartifact.Record(root, head, tree, "job-381", "owner", m.Artifacts); err != nil {
		t.Fatal(err)
	}
	arg := "/usr/bin/install " + "{artifact:out/distributed/lane-go}" + " /usr/local/bin/lane-go"
	if _, err := ExpandArtifacts(root, head, arg); err == nil {
		t.Fatal("CI-only expansion accepted a local fallback")
	}
	out, source, err := ExpandArtifactsFrom(root, head, arg, true)
	if err != nil || source != SourceLocal || !strings.Contains(out, filepath.Join(dir, "out/distributed/lane-go")) {
		t.Fatalf("local fallback: %q %q %v", out, source, err)
	}
	// A present but wrong CI artifact is a real failure, never a fallback.
	ciDir := filepath.Join(ciartifact.Base, "lane", head)
	if err := os.MkdirAll(ciDir, 0700); err != nil {
		t.Fatal(err)
	}
	wrong := []byte("host-built")
	if err := os.WriteFile(filepath.Join(ciDir, "lane-go"), wrong, 0600); err != nil {
		t.Fatal(err)
	}
	ciRaw, _ := json.Marshal(ciartifact.Manifest{Root: root, Commit: head, Tree: tree, Artifacts: []distributedci.Artifact{{Path: "out/distributed/lane-go", SHA256: digest, Bytes: int64(len(payload))}}})
	if err := os.WriteFile(filepath.Join(ciDir, "manifest.json"), ciRaw, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ExpandArtifactsFrom(root, head, arg, true); err == nil {
		t.Fatal("invalid present CI artifact fell back to local")
	}
}

func TestMissingRecipeArtifactRunsNoCommand(t *testing.T) {
	previous := pipeline.Exports
	pipeline.Exports = t.TempDir()
	t.Cleanup(func() { pipeline.Exports = previous })
	ran := false
	w := fakeWorker(t, true, func(Step, []string) ([]byte, error) { ran = true; return nil, nil })
	_, err := w.step(context.Background(), Step{Name: "install", Argv: []string{"/usr/bin/true", "--file={artifact:out/missing}"}}, nil, nil)
	if ran || err == nil || !strings.Contains(err.Error(), "next_safe_action = project_pipeline path="+w.root+" stages=[package]") {
		t.Fatalf("ran=%v err=%v", ran, err)
	}
	for _, arg := range []string{"{artifact:}", "{artifact:../private}", "{artifact:out/app"} {
		if _, err := ExpandArtifacts(w.root, w.res.Commit, arg); err == nil {
			t.Fatalf("accepted %q", arg)
		}
	}
}

func TestExternalRecipeRequiresReadyArtifact(t *testing.T) {
	good := Recipe{Steps: []Step{{Name: "install", Argv: []string{"/usr/bin/install", "-m", "0755", "{artifact:out/distributed/diag}", "/usr/local/bin/diag"}}}}
	if e := externalRecipe(good); e != nil {
		t.Fatal(e)
	}
	bad := good
	bad.Steps = append([]Step{{Name: "build", Argv: []string{"/usr/bin/make", "build"}}}, good.Steps...)
	if externalRecipe(bad) == nil {
		t.Fatal("host compilation allowed")
	}
	if externalRecipe(Recipe{Steps: []Step{{Name: "install", Argv: []string{"/usr/bin/install", "build/diag", "/usr/local/bin/diag"}}}}) == nil {
		t.Fatal("unverified local artifact allowed")
	}
}

func TestRecipeArtifactDigestOnlyUsesVerifiedSource(t *testing.T) {
	old := ciartifact.Base
	ciartifact.Base = t.TempDir()
	t.Cleanup(func() { ciartifact.Base = old })
	root := "/root/repos/lane"
	head := strings.Repeat("a", 40)
	payload := []byte("synthetic ARM64")
	digest := fmt.Sprintf("%x", sha256.Sum256(payload))
	const rel = "out/distributed/lane-go"
	dir := filepath.Join(ciartifact.Base, "lane", head)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, "lane-go")
	if err := os.WriteFile(dst, payload, 0600); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ciartifact.Manifest{
		Root: root, Commit: head, Tree: strings.Repeat("b", 40),
		Artifacts: []distributedci.Artifact{{Path: rel, SHA256: digest, Bytes: int64(len(payload))}},
	})
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	const placeholder = "{artifact_sha256:" + rel + "}"
	if got, err := ExpandArtifacts(root, head, "--sha256="+placeholder); err != nil || got != "--sha256="+digest {
		t.Fatalf("digest expansion got %q, %v", got, err)
	}
	for _, query := range []struct{ head, placeholder string }{
		{strings.Repeat("c", 40), placeholder},
		{head, "{artifact_sha256:}"},
		{head, "{artifact_sha256:" + rel},
	} {
		if _, err := ExpandArtifacts(root, query.head, query.placeholder); err == nil {
			t.Fatalf("unverified input accepted: %+v", query)
		}
	}
	if err := os.WriteFile(dst, []byte(strings.Repeat("x", len(payload))), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ExpandArtifacts(root, head, placeholder); err == nil {
		t.Fatal("digest emitted for tampered artifact")
	}
	if err := externalRecipe(Recipe{Steps: []Step{{Name: "install", Argv: []string{"/usr/bin/true", placeholder}}}}); err == nil {
		t.Fatal("a digest alone is not an artifact install path")
	}
}
