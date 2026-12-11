package cardcandidate

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitBumpPreservesCodeAndCheckout(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) ([]byte, error) {
		return exec.CommandContext(t.Context(), "git", append([]string{"-C", repo, "-c", "user.name=Test", "-c", "user.email=test@localhost"}, args...)...).CombinedOutput()
	}
	run := func(args ...string) string {
		t.Helper()
		raw, err := git(args...)
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, raw)
		}
		return strings.TrimSpace(string(raw))
	}
	write := func(path, raw string) {
		t.Helper()
		name := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(raw), 0644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-b", "main")
	write("internal/versionbump/version.go", "package versionbump\n\nconst Current = \"0.20.0\"\n")
	write("internal/mcpserver/server.go", "package server\n\nconst Version = versionbump.Current\n")
	run("add", ".")
	run("commit", "-m", "train")
	base := run("rev-parse", "HEAD")
	run("checkout", "-b", "agent/card")
	write("docs/card.md", "card changes\n")
	run("add", ".")
	run("commit", "-m", "card code")
	code := run("rev-parse", "HEAD")
	const branch = "card-release/test"
	head, err := CommitBump(t.Context(), repo, branch, "MCP-293", base, code, "0.20.1")
	if err != nil {
		t.Fatal(err)
	}
	c, err := VerifyCandidate(git, base, head)
	if err != nil || c != (Candidate{Card: "MCP-293", Base: base, Code: code, Version: "0.20.1"}) {
		t.Fatalf("candidate: %+v, %v", c, err)
	}
	if got := run("rev-parse", "HEAD"); got != code {
		t.Fatalf("checkout changed to %s", got)
	}
	if got := run("status", "--porcelain"); got != "" {
		t.Fatalf("checkout dirtied: %s", got)
	}
	if retry, err := CommitBump(t.Context(), repo, branch, "MCP-293", base, code, "0.20.1"); err != nil || retry != head {
		t.Fatalf("replay: %s, %v", retry, err)
	}

	run("checkout", "main")
	run("merge", "--ff-only", head)
	write("docs/other.md", "another card\n")
	run("add", ".")
	run("commit", "-m", "unrelated card")
	tip := run("rev-parse", "HEAD")
	deltas := []Delta{{Base: base, Code: code}}
	train, err := TrainCommit(t.Context(), repo, "train/rehearsal", tip, "0.21.0", deltas)
	if err != nil {
		t.Fatal(err)
	}
	if got := run("show", train+":internal/versionbump/version.go"); !strings.Contains(got, `const Current = "0.21.0"`) {
		t.Fatalf("minor version = %q", got)
	}
	if got := run("ls-tree", "-r", "--name-only", train, "--", "docs"); got != "docs/other.md" {
		t.Fatalf("revert should preserve the other card: %q", got)
	}
	if got := run("rev-parse", "HEAD"); got != tip {
		t.Fatalf("rehearsal changed main: %s", got)
	}
	if retry, err := TrainCommit(t.Context(), repo, "train/rehearsal", tip, "0.21.0", deltas); err != nil || retry != train {
		t.Fatalf("train replay: %s, %v", retry, err)
	}

	if _, err := VerifyCandidate(git, base, code); err == nil || !strings.Contains(err.Error(), "kind=card") {
		t.Fatalf("code without the release commit was accepted: %v", err)
	}
}
