package filesystem

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"mcpshka/internal/policy"
)

func TestCopyFileBinaryBetweenWorktrees(t *testing.T) {
	root := t.TempDir()
	s := New(&policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}})
	data := bytes.Repeat([]byte{0, 1, 2, 0xff}, 18000) // 72 KB binary
	src := filepath.Join(root, "wt-v83", "private", "v64_TEST.shortcut")
	os.MkdirAll(filepath.Dir(src), 0o755)
	if err := os.WriteFile(src, data, 0o600); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(root, "wt-v84", "private", "v64_TEST.shortcut")
	os.MkdirAll(filepath.Dir(dst), 0o755)
	out, err := s.CopyFile(src, dst, "")
	if err != nil || !out.Created || out.Bytes != len(data) {
		t.Fatalf("copy: %+v %v", out, err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatal("bytes differ")
	}
	if _, err := s.CopyFile(src, dst, ""); err == nil {
		t.Fatal("replaced an existing file without expected_sha256")
	}
	if _, err := s.CopyFile("/etc/hostname", filepath.Join(root, "x"), ""); err == nil {
		t.Fatal("copied from outside the allowed roots")
	}
	link := filepath.Join(root, "link")
	os.Symlink(src, link)
	if _, err := s.CopyFile(src, link, ""); err == nil {
		t.Fatal("wrote through a symlink destination")
	}
}
