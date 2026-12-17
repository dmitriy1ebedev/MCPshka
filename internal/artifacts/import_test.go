package artifacts

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestImportFileSealsReadyArtifact(t *testing.T) {
	i, _ := uploadFixture(t)
	data := bytes.Repeat([]byte("shortcut"), 9000) // 72 KB: three chunks
	src := filepath.Join(t.TempDir(), "V85.shortcut")
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	up, err := i.ImportFile("owner", "k1", "V85.shortcut", f)
	if err != nil || up.State != "ready" || up.Size != int64(len(data)) || up.SHA256 != digest(data) {
		t.Fatalf("import: %+v %v", up, err)
	}
	again, err := i.ImportFile("owner", "k1", "V85.shortcut", f)
	if err != nil || again.ID != up.ID || again.State != "ready" {
		t.Fatalf("retry: %+v %v", again, err)
	}
	empty := filepath.Join(t.TempDir(), "empty")
	os.WriteFile(empty, nil, 0o600)
	e, _ := os.Open(empty)
	defer e.Close()
	if _, err := i.ImportFile("owner", "k2", "empty", e); err == nil {
		t.Fatal("empty file imported")
	}
}
