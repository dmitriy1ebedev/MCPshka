package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSQLiteCapabilityRequiresSafeDiskIO(t *testing.T) {
	for _, tt := range []struct {
		name, disk, want string
	}{
		{"safe-wal", "printf 'length 8396800\\n65536\\nwal\\n[]\\n'", "3.46.1"},
		{"in-memory-only", "exit 4", ""},
		{"not-wal", "printf 'length 8396800\\n65536\\ndelete\\n[]\\n'", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "sqlite3")
			script := `#!/bin/sh
if [ "$1" = -version ]; then echo "3.46.1 fixture"; exit 0; fi
if [ "$1" != -safe ]; then echo "[]"; exit 0; fi
for last; do :; done
case "$last" in /*/*.db) ;; *) exit 5;; esac
input=$(cat)
case "$input" in *'journal_mode=WAL'*"SELECT json('[]')"*) ;; *) exit 6;; esac
` + tt.disk + "\n"
			if err := os.WriteFile(p, []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			if got := (toolchain{}).sqliteVersion(t.Context(), p); got != tt.want {
				t.Fatalf("advertised SQLite %q, want %q", got, tt.want)
			}
		})
	}
}
