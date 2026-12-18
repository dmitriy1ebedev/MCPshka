package gitprovider

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func gitFixture(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git failed (args=%q): %v, output %s", args, err, raw)
	}
}
func TestRepositoryObjectID(t *testing.T) {
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			remote := t.TempDir()
			gitFixture(t, dir, "init", "-b", "main", "--object-format="+format)
			gitFixture(t, remote, "init", "--bare", "-b", "main", "--object-format="+format)
			gitFixture(t, dir, "config", "user.name", "Test")
			gitFixture(t, dir, "config", "user.email", "test@example.invalid")
			gitFixture(t, dir, "commit", "--allow-empty", "-m", "base")
			gitFixture(t, dir, "push", remote, "HEAD:refs/heads/main")
			gitFixture(t, dir, "commit", "--allow-empty", "-m", "next")
			pattern, err := repositoryObjectID(ctx, dir)
			if err != nil {
				t.Fatal(err)
			}
			head, err := runGit(ctx, dir, "", "rev-parse", "HEAD")
			if err != nil || !pattern.MatchString(head) {
				t.Fatalf("invalid local HEAD %q: %v", head, err)
			}
			otherLength := 64
			if format == "sha256" {
				otherLength = 40
			}
			if pattern.MatchString(strings.Repeat("a", otherLength)) || pattern.MatchString(strings.Repeat("z", len(head))) {
				t.Fatal("accepted wrong object format or malformed object ID")
			}
			gitFixture(t, dir, "push", remote, head+":refs/heads/main")
			got, err := runGit(ctx, dir, "", "ls-remote", remote, "refs/heads/main")
			if err != nil || got != head+"\trefs/heads/main" {
				t.Fatalf("remote main = %q, %v; want %s", got, err, head)
			}
		})
	}
}

func TestFullHistoryScanRejectsDeletedSecret(t *testing.T) {
	dir := t.TempDir()
	gitFixture(t, dir, "init", "-b", "main")
	gitFixture(t, dir, "config", "user.name", "Test")
	gitFixture(t, dir, "config", "user.email", "test@example.invalid")
	path := filepath.Join(dir, "private.txt")
	if err := os.WriteFile(path, []byte("ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, dir, "add", "private.txt")
	gitFixture(t, dir, "commit", "-m", "first")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, dir, "add", "-u")
	gitFixture(t, dir, "commit", "-m", "removed")
	err := preflightGitHistory(context.Background(), dir)
	if err == nil || !strings.Contains(err.Error(), "SECRET_PATTERN_DETECTED") {
		t.Fatalf("secret in deleted historical blob not held: %v", err)
	}
	if strings.Contains(err.Error(), "ABCDEFGHIJKLMNOPQRSTUVWXYZ") {
		t.Fatal("error contains sensitive bytes")
	}
}
func TestFullHistoryScanBenign(t *testing.T) {
	dir := t.TempDir()
	gitFixture(t, dir, "init", "-b", "main")
	gitFixture(t, dir, "config", "user.name", "Test")
	gitFixture(t, dir, "config", "user.email", "test@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, dir, "add", "main.go")
	gitFixture(t, dir, "commit", "-m", "hello")
	if err := preflightGitHistory(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
}
func TestResolveProviderPushRemote(t *testing.T) {
	const approved = "https://github.com/owner/repo.git"
	const other = "https://github.com/someone/other.git"

	for _, tc := range []struct {
		name, named, origin, pushURL, extraURL, want string
		site                                         Site
	}{
		{name: "canonical origin fallback", site: GitHub, origin: approved},
		{name: "named provider wins", site: GitHub, named: approved, origin: other},
		{name: "named mismatch never falls back", site: GitHub, named: other, origin: approved, want: "REMOTE_URL_MISMATCH"},
		{name: "origin must match exactly", site: GitHub, origin: other, want: "REMOTE_URL_MISMATCH"},
		{name: "absent remote", site: GitHub, want: "REMOTE_NOT_CONFIGURED"},
		{name: "ambiguous origin", site: GitHub, origin: approved, extraURL: other, want: "REMOTE_URL_MISMATCH"},
		{name: "different push remote", site: GitHub, origin: approved, pushURL: other, want: "REMOTE_URL_MISMATCH"},
		{name: "no fallback for other providers", site: GitVerse, origin: approved, want: "REMOTE_NOT_CONFIGURED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			gitFixture(t, dir, "init", "-b", "main")
			if tc.named != "" {
				gitFixture(t, dir, "remote", "add", string(tc.site), tc.named)
			}
			if tc.origin != "" {
				gitFixture(t, dir, "remote", "add", "origin", tc.origin)
			}
			if tc.pushURL != "" {
				gitFixture(t, dir, "remote", "set-url", "--push", "origin", tc.pushURL)
			}
			if tc.extraURL != "" {
				gitFixture(t, dir, "remote", "set-url", "--add", "origin", tc.extraURL)
			}
			err := validatePushRemote(context.Background(), dir, tc.site, approved)
			if tc.want == "" {
				if err != nil {
					t.Fatalf("approved remote refused: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "https://") {
				t.Fatalf("want safe error %q, got %v", tc.want, err)
			}
		})
	}
}

func TestProviderURLAllowlist(t *testing.T) {
	for _, site := range []Site{GitHub, GitVerse, MosHub} {
		u, err := remoteURL(site, "owner", "repo")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(u, "https://") || !strings.HasSuffix(u, "/owner/repo.git") {
			t.Fatalf("invalid remote: %s", u)
		}
		if _, err := remoteURL(site, "owner/evil", "repo"); err == nil {
			t.Fatal("slash owner permitted")
		}
		if _, err := remoteURL(site, "owner", "../evil"); err == nil {
			t.Fatal("traversal repo permitted")
		}
	}
}
