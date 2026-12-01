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
	write("VERSION", "0.20.0\n")
	write("internal/mcpserver/server.go", "package server\nconst Version = \"0.20.0\"\n")
	write("internal/rootbroker/health.go", "package broker\nconst BrokerVersion = \"0.20.0\"\n")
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
	if _, err := VerifyCandidate(git, base, code); err == nil || !strings.Contains(err.Error(), "kind=card") {
		t.Fatalf("code without the release commit was accepted: %v", err)
	}
}
