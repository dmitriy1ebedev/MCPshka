package artifacts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenPublicationExportRejectsEscapeAndAliases(t *testing.T) {
	root := t.TempDir()
	good := filepath.Join(root, "audit.txt")
	if err := os.WriteFile(good, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := openPublicationExport(root, good, 5)
	if err != nil {
		t.Fatal(err)
	}
	f.Close()
	if f, err := openPublicationExport(root, good, 6); err == nil {
		f.Close()
		t.Fatal("size drift accepted")
	}
	out := filepath.Join(t.TempDir(), "private.txt")
	if err := os.WriteFile(out, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if f, err := openPublicationExport(root, out, 5); err == nil {
		f.Close()
		t.Fatal("escaped export root")
	}
	link := filepath.Join(root, "alias.txt")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	if f, err := openPublicationExport(root, link, 5); err == nil {
		f.Close()
		t.Fatal("symlink accepted")
	}
}
