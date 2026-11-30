package site

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOverlayWinsOverDocumentationDefault(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPSHKA_SITE_DIR", dir)
	if FQDN() != "h96-host.example.ts.net" || Value(LANIP) != "192.0.2.10" {
		t.Fatal("defaults are not documentation values", FQDN(), Value(LANIP))
	}
	if err := os.WriteFile(filepath.Join(dir, "10-site.env"), []byte("# box\nMCPSHKA_SITE_HOST=box\nMCPSHKA_SITE_LAN_IP=\"198.51.100.7\"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if FQDN() != "box.example.ts.net" || Value(LANIP) != "198.51.100.7" {
		t.Fatal("overlay ignored", FQDN(), Value(LANIP))
	}
}
