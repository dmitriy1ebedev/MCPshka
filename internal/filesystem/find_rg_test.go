package filesystem

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindRipgrepFastPathParsing(t *testing.T) {
	s, root := testService(t)
	fake := filepath.Join(root, "fake-rg")
	script := "#!/bin/sh\nprintf '%s\\n' '{\"type\":\"match\",\"data\":{\"path\":{\"text\":\"/tmp/fake.txt\"},\"lines\":{\"text\":\"needle line\\n\"},\"line_number\":7}}'\n"
	if err := os.WriteFile(fake, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	s.rgPath = fake

	out, err := s.Find(root, "needle", "content", 10)
	if err != nil {
		t.Fatal(err)
	}
	if out.Engine != "ripgrep" || len(out.Matches) != 1 {
		t.Fatalf("unexpected ripgrep result: %+v", out)
	}
	if out.Matches[0].Path != "/tmp/fake.txt" || out.Matches[0].Line != 7 || out.Matches[0].Text != "needle line" {
		t.Fatalf("bad parsed match: %+v", out.Matches[0])
	}
}

func TestFindFallsBackWhenRipgrepFails(t *testing.T) {
	s, root := testService(t)
	fake := filepath.Join(root, "fake-rg")
	if err := os.WriteFile(fake, []byte("#!/bin/sh\nexit 2\n"), 0700); err != nil {
		t.Fatal(err)
	}
	s.rgPath = fake
	if err := os.WriteFile(filepath.Join(root, "real.txt"), []byte("fallback needle\n"), 0600); err != nil {
		t.Fatal(err)
	}

	out, err := s.Find(root, "needle", "content", 10)
	if err != nil {
		t.Fatal(err)
	}
	if out.Engine != "pure-go" || len(out.Matches) != 1 {
		t.Fatalf("fallback failed: %+v", out)
	}
}
