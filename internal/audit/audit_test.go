package audit

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactArgs(t *testing.T) {
	got := RedactArgs([]string{"--user", "alice", "--password", "hunter2", "token=abc", "--safe=value"})
	joined := strings.Join(got, " ")
	if strings.Contains(joined, "hunter2") || strings.Contains(joined, "abc") {
		t.Fatalf("secret leaked: %q", joined)
	}
	if !strings.Contains(joined, "[REDACTED]") {
		t.Fatalf("redaction marker missing: %q", joined)
	}
}

func TestRotationAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "audit.jsonl")
	l, err := New(path, 1)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Log(Event{Type: "first", Args: []string{"token=secret"}}); err != nil {
		t.Fatal(err)
	}
	if err := l.Log(Event{Type: "second"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path + ".1"); err != nil {
		t.Fatalf("rotation missing: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatalf("audit permissions = %o", info.Mode().Perm())
	}
	f, err := os.Open(path + ".1")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	var text string
	for sc.Scan() {
		text += sc.Text()
	}
	if strings.Contains(text, "secret") {
		t.Fatalf("rotated log contains secret: %q", text)
	}
}
