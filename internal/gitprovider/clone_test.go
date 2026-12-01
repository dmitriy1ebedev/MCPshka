package gitprovider

import (
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCloneRefusesNonEmptyAndForeignPaths(t *testing.T) {
	c := &Client{site: GitVerse, token: func(Site) (string, error) { t.Fatal("token read before path checks"); return "", nil }}
	if _, err := c.Clone(context.Background(), "/tmp/x", "o", "r"); err == nil {
		t.Fatal("path outside /root/repos accepted")
	}
	if _, err := os.Stat("/root/repos"); err != nil {
		t.Skip("needs /root/repos")
	}
	dir, err := os.MkdirTemp("/root/repos", "clone-test-")
	if err != nil {
		t.Skip("cannot create under /root/repos")
	}
	defer os.RemoveAll(dir)
	_ = os.WriteFile(filepath.Join(dir, "keep"), []byte("x"), 0o600)
	if _, err := c.Clone(context.Background(), dir, "o", "r"); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Fatal("non-empty directory accepted", err)
	}
}

func TestAuthHeaderPerProvider(t *testing.T) {
	if authHeader(GitVerse, "t") != "Authorization: Bearer t" {
		t.Fatal("gitverse")
	}
	if authHeader(MosHub, "t") != "Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("oauth2:t")) {
		t.Fatal("moshub")
	}
	if authHeader(GitHub, "t") != "Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:t")) {
		t.Fatal("github")
	}
}
