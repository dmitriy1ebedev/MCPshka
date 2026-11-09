package hosttriage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestVolatileJournalWarns(t *testing.T) {
	dir := t.TempDir()
	old := journalRoot
	journalRoot = dir
	defer func() { journalRoot = old }()
	os.MkdirAll(filepath.Join(dir, "var/log/journal/abc"), 0o755)
	os.MkdirAll(filepath.Join(dir, "run/log/journal/abc"), 0o755)
	os.WriteFile(filepath.Join(dir, "run/log/journal/abc/system.journal"), nil, 0o644)
	if _, ok := volatileJournal(); !ok {
		t.Fatal("volatile journal not flagged")
	}
	os.WriteFile(filepath.Join(dir, "var/log/journal/abc/system.journal"), nil, 0o644)
	if _, ok := volatileJournal(); ok {
		t.Fatal("persistent journal flagged")
	}
}
