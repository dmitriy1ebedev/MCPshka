package site

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCredentialPrefersSystemdCredentials(t *testing.T) {
	dir, old := t.TempDir(), filepath.Join(t.TempDir(), "token")
	os.WriteFile(old, []byte("old"), 0600)
	t.Setenv("CREDENTIALS_DIRECTORY", dir)
	if raw, err := Credential("gitverse-token", old); err != nil || string(raw) != "old" {
		t.Fatal("fallback file not read", string(raw), err)
	}
	os.WriteFile(filepath.Join(dir, "mcpshka.gitverse-token"), []byte("cred"), 0600)
	if raw, _ := Credential("gitverse-token", old); string(raw) != "cred" {
		t.Fatal("credential ignored", string(raw))
	}
	if raw, _ := Credential("../x", old); string(raw) != "old" {
		t.Fatal("path in a credential name accepted")
	}
}
