package versionbump

import (
	"os"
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

func TestFirstPostBootstrapBumpAlsoSwitchesTheController(t *testing.T) {
	from, to := Version{27, 14}, Version{27, 15}
	read := func(path string) ([]byte, error) {
		switch path {
		case SourcePath:
			return []byte("package versionbump\n\nconst Current = \"0.27.14\"\n"), nil
		case bootstrapControllerPath:
			return []byte("package mcpserver\n\nimport (\n\t\"context\"\n)\n\nconst Version = \"0.27.14\"\n"), nil
		default:
			return nil, os.ErrNotExist
		}
	}
	edits, err := PlanFrom(read, from, to)
	if err != nil || len(edits) != 2 || !strings.Contains(string(edits[1].After), "const Version = versionbump.Current") || !strings.Contains(string(edits[1].After), "\"mcpshka/internal/versionbump\"") {
		t.Fatalf("compatibility transition: %v %v", edits, err)
	}
}

func TestReadRejectsMalformedCanonicalSource(t *testing.T) {
	for _, value := range []string{
		"var Current = \"0.27.14\"",
		"const Current = \"0.027.14\"",
		"const Current = \"0.27.14\"\nconst Current = \"0.27.15\"",
		"`const Current = \"0.27.14\"`",
	} {
		read := func(string) ([]byte, error) { return []byte("package versionbump\n" + value + "\n"), nil }
		if got, err := Read(read); err == nil {
			t.Fatalf("accepted %q as %v", value, got)
		}
	}
}

func TestPlanNewReleaseNeedsOnlyOnePin(t *testing.T) {
	read := func(path string) ([]byte, error) {
		switch path {
		case "internal/versionbump/version.go":
			return []byte("package versionbump\n\nconst Current = \"0.20.0\"\n"), nil
		case "internal/mcpserver/server.go":
			return []byte("package mcpserver\n\nconst Version = versionbump.Current\n"), nil
		default:
			return nil, os.ErrNotExist
		}
	}
	edits, err := PlanFrom(read, Version{20, 0}, Version{20, 1})
	if err != nil || len(edits) != 1 || edits[0].Path != "internal/versionbump/version.go" || !strings.Contains(string(edits[0].After), "0.20.1") {
		t.Fatalf("single-pin bump: %v %v", edits, err)
	}
}

func TestNoRootVersionFile(t *testing.T) {
	if _, err := os.Stat("../../VERSION"); !os.IsNotExist(err) {
		t.Fatalf("MCPshka must not use a root VERSION file: %v", err)
	}
}
