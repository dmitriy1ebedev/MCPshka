package versionbump

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersions(t *testing.T) {
	for _, bad := range []string{"1.20.1", "0.020.1", "0.20.01", "0.20", "0.20.1000000"} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	v, _ := Parse("0.20.0")
	if _, ok := v.PreviousCard(); ok {
		t.Fatal("train can roll back along card lane")
	}
	next, err := v.NextCard()
	previous, ok := next.PreviousCard()
	if err != nil || next.String() != "0.20.1" || !ok || previous != v || next.Train() != v {
		t.Fatalf("next=%v previous=%v err=%v", next, previous, err)
	}
	if _, err := (Version{20, 999999}).NextCard(); err == nil {
		t.Fatal("overflow accepted")
	}
}

func TestPlanChangesAllPinsTogether(t *testing.T) {
	root := t.TempDir()
	pins := map[string]string{
		"VERSION":                       "0.20.0\n",
		"internal/mcpserver/server.go":  "package mcpserver\nconst Version = \"0.20.0\"\n",
		"internal/rootbroker/health.go": "package rootbroker\nconst BrokerVersion = \"0.20.0\"\n",
	}
	for path, body := range pins {
		target := filepath.Join(root, path)
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	edits, err := Plan(root, Version{20, 0}, Version{20, 1})
	if err != nil || len(edits) != 3 {
		t.Fatalf("edits=%v err=%v", edits, err)
	}
	for _, e := range edits {
		if string(e.Before) != pins[e.Path] || string(e.After) != strings.Replace(pins[e.Path], "0.20.0", "0.20.1", 1) {
			t.Fatalf("bad edit %v", e)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "VERSION"), []byte("0.19.9\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if edits, err := Plan(root, Version{20, 0}, Version{20, 1}); err == nil || edits != nil {
		t.Fatalf("divergent pins accepted: %v %v", edits, err)
	}
}
