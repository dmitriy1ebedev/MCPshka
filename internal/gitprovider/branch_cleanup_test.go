package gitprovider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanupRejectsUnsafeRefs(t *testing.T) {
	sha := strings.Repeat("a", 40)
	for _, name := range []string{"main", "MASTER", "release/v1.3.6", "..", "tag^", "foo//bar", "a/.hidden", "a/b.lock", "--mirror", "heads/*"} {
		t.Run(name, func(t *testing.T) {
			in := CleanupInput{ArchivePrefix: "refs/archive/test", Branches: []CleanupBranch{{Name: name, ExpectedSHA: sha}}}
			if _, err := in.normalized(); err == nil {
				t.Fatal("unsafe name accepted")
			}
		})
	}
	in := CleanupInput{ArchivePrefix: "refs/archive/test", Branches: []CleanupBranch{{Name: "feature/used", ExpectedSHA: sha}, {Name: "develop", ExpectedSHA: sha}}}
	got, err := in.normalized()
	if err != nil || got[0].Name != "develop" || in.Branches[0].Name != "feature/used" {
		t.Fatalf("bad normalization: %v %v", got, err)
	}
	in.Branches = append(in.Branches, in.Branches[0])
	if _, err := in.normalized(); err == nil {
		t.Fatal("duplicate accepted")
	}
}

func TestCleanupOpenPullHeadsAndBases(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/repos/owner/repo/pulls" || r.URL.Query().Get("state") != "open" {
			t.Error("wrong PR request")
			w.WriteHeader(400)
			return
		}
		fmt.Fprint(w, `[{"state":"open","head":{"ref":"fork-work","repo":{"full_name":"another/repo"}},"base":{"ref":"old-base","repo":{"full_name":"owner/repo"}}},{"state":"open","head":{"ref":"local-work","repo":{"full_name":"owner/repo"}},"base":{"ref":"main","repo":{"full_name":"owner/repo"}}}]`)
	}))
	defer server.Close()
	c := &Client{site: GitHub, base: server.URL, http: server.Client(), token: func(Site) (string, error) { return "test-token", nil }}
	refs, err := c.cleanupOpenPulls(context.Background(), "/repos/owner/repo", "owner/repo")
	if err != nil || !refs["old-base"] || !refs["local-work"] || refs["fork-work"] {
		t.Fatalf("wrong protection: %v %v", refs, err)
	}
}

func TestCleanupAtomicCASRejectsMovedBranch(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	remote := t.TempDir()
	cmd := func(dir string, args ...string) string {
		t.Helper()
		value, err := runGit(ctx, dir, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return value
	}
	cmd(remote, "init", "--bare", "--template=")
	cmd(dir, "init", "--template=")
	cmd(dir, "-c", "user.name=Tester", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "old")
	original := cmd(dir, "rev-parse", "HEAD")
	cmd(dir, "push", remote, "HEAD:refs/heads/main", "HEAD:refs/heads/develop", "HEAD:refs/heads/another")
	cmd(dir, "-c", "user.name=Tester", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "new")
	moved := cmd(dir, "rev-parse", "HEAD")
	cmd(dir, "push", remote, "HEAD:refs/heads/another")
	pinned := []CleanupBranch{{Name: "develop", ExpectedSHA: original}, {Name: "another", ExpectedSHA: original}}
	inner := func(in []CleanupBranch) []string {
		a := cleanupPushArgs(remote, in)
		if len(a) < 10 || a[3] != "protocol.https.allow=always" {
			t.Fatal("missing transport restrictions")
		}
		// Test fixtures run against a local bare receiver rather than GitHub.
		a[3] = "protocol.file.allow=always"
		return a
	}
	if _, err := runGit(ctx, dir, "", inner(pinned)...); err == nil {
		t.Fatal("stale archive unexpectedly deleted refs")
	}
	if got := cmd(remote, "rev-parse", "refs/heads/develop"); got != original {
		t.Fatal("partial deletion")
	}
	if got := cmd(remote, "rev-parse", "refs/heads/another"); got != moved {
		t.Fatal("moved branch changed")
	}
	pinned[1].ExpectedSHA = moved
	cmd(dir, inner(pinned)...)
	if got := cmd(remote, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "refs/heads/main" {
		t.Fatalf("remaining refs = %q", got)
	}
}

func TestArchiveConnectivityFailsOnMissingBlob(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	cmd := func(args ...string) string {
		t.Helper()
		value, err := runGit(ctx, dir, "", args...)
		if err != nil {
			t.Fatalf("%v: %v", args, err)
		}
		return value
	}
	cmd("init", "--template=")
	if err := os.WriteFile(filepath.Join(dir, "fixture"), []byte("archive data"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd("add", "fixture")
	cmd("-c", "user.name=Tester", "-c", "user.email=test@example.test", "commit", "-m", "with blob")
	sha := cmd("rev-parse", "HEAD:fixture")
	cmd("rev-list", "--objects", "--missing=error", "--quiet", "HEAD")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", sha[:2], sha[2:])); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, dir, "", "rev-list", "--objects", "--missing=error", "--quiet", "HEAD"); err == nil {
		t.Fatal("archive with missing blob incorrectly accepted")
	}
}
