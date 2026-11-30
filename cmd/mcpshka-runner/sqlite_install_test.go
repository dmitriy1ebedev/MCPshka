package main

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type sqliteFixtureTransport func(*http.Request) (*http.Response, error)

func (f sqliteFixtureTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPrepareSQLiteInstallsPrivateBinaryForOldSystemSQLite(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sqlite3"), []byte("#!/bin/sh\necho '3.45.1 fixture'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	var payload bytes.Buffer
	z := zip.NewWriter(&payload)
	entry, err := z.Create("sqlite-tools-linux-x64/sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(entry, "#!/bin/sh\nif [ \"$1\" = -version ]; then echo '3.46.1 fixture'; else echo fts5; fi\n"); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	old := http.DefaultClient
	t.Cleanup(func() { http.DefaultClient = old })
	http.DefaultClient = &http.Client{Transport: sqliteFixtureTransport(func(r *http.Request) (*http.Response, error) {
		var body io.Reader
		switch r.URL.String() {
		case "https://sqlite.org/download.html":
			body = strings.NewReader("PRODUCT,3.46.1,2024/sqlite-tools-linux-x64-3460100.zip,fixture")
		case "https://sqlite.org/2024/sqlite-tools-linux-x64-3460100.zip":
			body = bytes.NewReader(payload.Bytes())
		default:
			return nil, fmt.Errorf("unexpected download %s", r.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(body)}, nil
	})}
	tools := newToolchain(t.TempDir(), t.TempDir())
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		if path, version := tools.prepareSQLite(t.Context()); path != "" || version != "" {
			t.Fatalf("unsupported system SQLite should not be advertised: %q %q", path, version)
		}
		// Exercise the download and validation with a portable shell fixture.
		if err := tools.installSQLite(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	path, version := tools.prepareSQLite(t.Context())
	if path != filepath.Join(tools.bin, "sqlite3") || version != "3.46.1" {
		t.Fatalf("prepared SQLite = %q %q", path, version)
	}
}
