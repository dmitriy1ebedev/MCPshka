package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"mcpshka/internal/sqlitecli"
)

const (
	sqliteArchiveURL    = "https://sqlite.org/2024/sqlite-tools-linux-x64-3460100.zip"
	sqliteArchiveSHA256 = "89334888e105238bb3be725d50a73787453293e5cbd38863ac834518fe74b082"
)

func (t toolchain) sqliteVersion(ctx context.Context, p string) string {
	if p == "" {
		return ""
	}
	raw, err := t.probe(ctx, 5*time.Second, p, "-version")
	fields := strings.Fields(string(raw))
	if err != nil || len(fields) == 0 || !sqlitecli.Supported(fields[0]) {
		return ""
	}
	out, err := t.probe(ctx, 5*time.Second, p, "-batch", "-bail", "-init", "/dev/null", ":memory:",
		"CREATE VIRTUAL TABLE probe USING fts5(body); SELECT json('[]');")
	if err != nil || strings.TrimSpace(string(out)) != "[]" {
		return ""
	}
	return fields[0]
}

func (t toolchain) prepareSQLite(ctx context.Context) (string, string) {
	private := filepath.Join(t.bin, "sqlite3")
	system, _ := exec.LookPath("sqlite3")
	for _, p := range []string{private, system} {
		if v := t.sqliteVersion(ctx, p); v != "" {
			absolute, err := filepath.Abs(p)
			if err == nil {
				return absolute, v
			}
		}
	}
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		fmt.Fprintln(os.Stderr, "sqlite3: need version >= 3.46 with FTS5 and JSON; automatic install is available on linux/amd64")
		return "", ""
	}
	version, err := t.installSQLite(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sqlite3:", err)
		return "", ""
	}
	return private, version
}

func (t toolchain) installSQLite(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	body, err := download(ctx, sqliteArchiveURL)
	if err != nil {
		return "", err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, 32<<20))
	if err != nil {
		return "", err
	}
	return t.installSQLiteArchive(ctx, raw, sqliteArchiveSHA256)
}

func (t toolchain) installSQLiteArchive(ctx context.Context, raw []byte, checksum string) (string, error) {
	if fmt.Sprintf("%x", sha256.Sum256(raw)) != checksum {
		return "", fmt.Errorf("SQLite archive SHA-256 mismatch")
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", err
	}
	for _, entry := range z.File {
		if filepath.Base(entry.Name) != "sqlite3" || entry.UncompressedSize64 > 20<<20 {
			continue
		}
		src, err := entry.Open()
		if err != nil {
			return "", err
		}
		defer src.Close()
		if err := os.MkdirAll(t.bin, 0700); err != nil {
			return "", err
		}
		f, err := os.CreateTemp(t.bin, ".sqlite3-")
		if err != nil {
			return "", err
		}
		defer os.Remove(f.Name())
		_, err = io.Copy(f, io.LimitReader(src, int64(entry.UncompressedSize64)+1))
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return "", err
		}
		if err := os.Chmod(f.Name(), 0755); err != nil {
			return "", err
		}
		version := t.sqliteVersion(ctx, f.Name())
		if version == "" {
			return "", fmt.Errorf("downloaded sqlite3 lacks version >= 3.46, FTS5 or JSON")
		}
		if err := os.Rename(f.Name(), filepath.Join(t.bin, "sqlite3")); err != nil {
			return "", err
		}
		return version, nil
	}
	return "", fmt.Errorf("sqlite3 missing from archive")
}
