package projectrelease

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/ciartifact"
	"mcpshka/internal/distributedci"
	"mcpshka/internal/pipeline"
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
