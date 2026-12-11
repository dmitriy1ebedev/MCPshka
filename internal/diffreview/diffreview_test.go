package diffreview

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func put(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReviewFindsMissingAndExcludedImports(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	dir := t.TempDir()
	run(t, dir, "init", "-q", "-b", "main")
	put(t, dir, "go.mod", "module example.com/m\n\ngo 1.22\n")
	put(t, dir, "internal/a/a.go", "package a\n")
	put(t, dir, "internal/secret/s.go", "package secret\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "base")
	base := run(t, dir, "rev-parse", "HEAD")
	put(t, dir, "internal/b/b.go", "package b\n\nimport (\n\t\"fmt\"\n\t_ \"example.com/m/internal/a\"\n\t_ \"example.com/m/packaging/native\"\n\t_ \"example.com/m/internal/secret\"\n)\n\nvar _ = fmt.Sprint\n")
	put(t, dir, "internal/secret/t.go", "package secret\n\nimport _ \"example.com/m/internal/a\"\n")
	run(t, dir, "add", ".")
	run(t, dir, "commit", "-qm", "change")
	head := run(t, dir, "rev-parse", "HEAD")
	excluded := func(rel string) bool { return strings.HasPrefix(rel, "internal/secret/") }
	got, err := Review(context.Background(), Repo(dir), base, head, excluded)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"internal/b/b.go imports example.com/m/internal/secret, which the open-core export leaves out",
		"internal/b/b.go imports example.com/m/packaging/native: no Go package there",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("findings:\n%s", strings.Join(got, "\n"))
	}
	if got, err := Review(context.Background(), Repo(dir), base, base, excluded); err != nil || len(got) != 0 {
		t.Fatalf("empty diff: %v %v", got, err)
	}
}
