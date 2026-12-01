package versionbump

import (
	"errors"
	"strings"
	"testing"
)

func TestBadgeEdits(t *testing.T) {
	readme := `<img src="https://img.shields.io/badge/version-0.20.0-2ea44f" alt="version 0.20.0">`
	read := func(path string) ([]byte, error) {
		if path == "README.md" {
			return []byte(readme), nil
		}
		return nil, errors.New("absent")
	}
	edits := badgeEdits(read, Version{20, 0}, Version{21, 0})
	if len(edits) != 1 || edits[0].Path != "README.md" {
		t.Fatalf("%+v", edits)
	}
	after := string(edits[0].After)
	if !strings.Contains(after, "version-0.21.0-") || !strings.Contains(after, `alt="version 0.21.0"`) || strings.Contains(after, "0.20.0") {
		t.Fatal(after)
	}
	if edits := badgeEdits(read, Version{19, 0}, Version{21, 0}); edits != nil {
		t.Fatal("a README without the old badge was edited")
	}
}
