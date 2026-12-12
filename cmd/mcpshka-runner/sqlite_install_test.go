package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type sqliteFixtureTransport func(*http.Request) (*http.Response, error)

func (f sqliteFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestInstallSQLiteChecksArchiveBeforeReplacingBinary(t *testing.T) {
	systemBin := t.TempDir()
	t.Setenv("PATH", systemBin)
	tools := newToolchain(t.TempDir(), t.TempDir())
	if err := os.MkdirAll(tools.bin, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(tools.bin, "sqlite3")
	const old = "#!/bin/sh\necho '3.45.1 fixture'\n"
	if err := os.WriteFile(path, []byte(old), 0700); err != nil {
		t.Fatal(err)
	}
	var payload bytes.Buffer
	z := zip.NewWriter(&payload)
	entry, err := z.Create("sqlite-tools-linux-x64/sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, "#!/bin/sh\nif [ \"$1\" = -version ]; then echo '3.46.1 fixture'; exit 0; fi\n[ \"$1\" = -safe ] || exit 2\nprintf 'length 8396800\\n65536\\nwal\\n[]\\n'\n"); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	client := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = client })
	http.DefaultClient = &http.Client{Transport: sqliteFixtureTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != sqliteArchiveURL {
			return nil, fmt.Errorf("unexpected download %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(payload.Bytes()))}, nil
	})}
	if _, err := tools.installSQLite(t.Context()); err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("unverified archive: %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != old {
		t.Fatalf("unverified archive replaced cached SQLite: %q, %v", got, err)
	}
	checksum := fmt.Sprintf("%x", sha256.Sum256(payload.Bytes()))
	if version, err := tools.installSQLiteArchive(t.Context(), payload.Bytes(), checksum); err != nil || version != "3.46.1" {
		t.Fatalf("verified archive: %q, %v", version, err)
	}
	if got, version := tools.prepareSQLite(t.Context()); got != path || version != "3.46.1" {
		t.Fatalf("prepared SQLite = %q %q", got, version)
	}
}
