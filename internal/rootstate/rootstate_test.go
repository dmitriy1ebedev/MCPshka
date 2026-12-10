package rootstate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteJSONExclusiveAndReplace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rec.json")
	if err := WriteJSON(path, map[string]string{"state": "a"}, true); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(path, map[string]string{"state": "b"}, true); err == nil {
		t.Fatal("exclusive write replaced an existing record")
	}
	if err := WriteJSON(path, map[string]string{"state": "c"}, false); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "{\"state\":\"c\"}\n" {
		t.Fatalf("%q %v", raw, err)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if err := WriteJSON(path, strings.Repeat("x", MaxRecord), false); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized record: %v", err)
	}
}

func TestWriteJSONRefusesSymlink(t *testing.T) {
	dir := t.TempDir()
	target, link := filepath.Join(dir, "target"), filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteJSON(link, 1, true); err == nil {
		t.Fatal("exclusive write followed a symlink")
	}
	if _, err := os.Lstat(target); err == nil {
		t.Fatal("symlink target created")
	}
}

func TestOpenLockedAndSaveJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "ledger.json")
	f, err := OpenLocked(path)
	if os.Geteuid() != 0 {
		// A file not owned by root is unsafe by design.
		if !errors.Is(err, ErrUnsafe) {
			t.Fatalf("non-root file accepted: %v", err)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := SaveJSON(f, map[string]int{"step": 7}); err != nil {
		t.Fatal(err)
	}
	if err := SaveJSON(f, map[string]int{"s": 1}); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{\"s\":1}\n" {
		t.Fatalf("not rewritten in place: %q", raw)
	}
}

func TestTraversableDirIsOwned0711AndRefusesSymlinks(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "scratch")
	if err := TraversableDir(dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(dir); err != nil || info.Mode().Perm() != 0711 {
		t.Fatalf("mode: %v %v", info, err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := TraversableDir(link); err == nil {
		t.Fatal("symlink accepted")
	}
}
