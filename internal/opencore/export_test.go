package opencore

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func gitRepo(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	dir := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1"}
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", "-A")
	run("commit", "-q", "-m", "x")
	return dir, run("rev-parse", "HEAD")
}

const policy = `{"repository":"o/r","exclude":["docs/history","docs/ISSUE_*.md"],"fixtures":["fake_test.go"]}`

func TestExportIsTreeAsIsAndBlocksOwnerIdentifiers(t *testing.T) {
	files := map[string]string{
		ConfigPath:                        policy,
		"main.go":                         "package main // bind 192.0.2.10; peer host.example.ts.net\n",
		"docs/history/x.md":               "секрет владельца",
		"docs/ISSUE_REGISTRY_1.md":        "карточки",
		"README.md":                       "# MCP\n\nExisting version text\n",
		"README.ru.md":                    "# MCP\r\n\r\nОписание\r\n",
		"internal/versionbump/version.go": "package versionbump\nconst Current = \"0.20.1\"\n",
		"docs/README.md":                  "MAC 02:00:00:00:00:46",
		"fake_test.go":                    "var k = \"ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890\"\n",
	}
	rules := []Rule{{From: "192.168.9.73", To: "192.0.2.10"}, {From: "tail9.ts.net", To: "example.ts.net"}}
	repo, commit := gitRepo(t, files)
	dest := filepath.Join(t.TempDir(), "out")
	m, err := Export(context.Background(), repo, commit, dest, rules)
	if err != nil {
		t.Fatalf("%v %+v", err, m.Blocking)
	}
	if m.Files != 6 || m.Excluded != 3 || m.Replaced != 0 {
		t.Fatalf("manifest %+v", m)
	}
	for _, name := range []string{"main.go", "README.md", "README.ru.md", "internal/versionbump/version.go", "docs/README.md", "fake_test.go"} {
		got, err := os.ReadFile(filepath.Join(dest, name))
		if err != nil || string(got) != files[name] {
			t.Fatalf("export did not preserve %s: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "docs/history")); !os.IsNotExist(err) {
		t.Fatal("excluded folder exported")
	}
	again := filepath.Join(t.TempDir(), "again")
	if m2, err := Export(context.Background(), repo, commit, again, rules); err != nil || m2.Digest != m.Digest {
		t.Fatalf("export is not deterministic: %v %s %s", err, m2.Digest, m.Digest)
	}
	files["main.go"] = "package main\n// bind 192.168.9.73; peer host.tail9.ts.net\n"
	repo, commit = gitRepo(t, files)
	m, err = Export(context.Background(), repo, commit, filepath.Join(t.TempDir(), "leak"), rules)
	if !errors.Is(err, ErrBlocked) || len(m.Blocking) == 0 || !strings.Contains(err.Error(), "main.go:2:owner_identifier") || strings.Contains(err.Error(), rules[0].From) {
		t.Fatalf("owner value exported: %v %+v", err, m.Blocking)
	}
}

func TestExportOverlayReplacesPublicCI(t *testing.T) {
	repo, commit := gitRepo(t, map[string]string{
		ConfigPath:       `{"repository":"o/r","overlay":"packaging/opencore/public"}`,
		".gitlab-ci.yml": "private snapshots only\n",
		"packaging/opencore/public/.gitlab-ci.yml":          "public main\n",
		"packaging/opencore/public/.github/workflows/a.yml": "on: push\n",
		"LICENSE": "Apache License\n",
	})
	dest := filepath.Join(t.TempDir(), "out")
	m, err := Export(context.Background(), repo, commit, dest, nil)
	if err != nil {
		t.Fatal(err)
	}
	ci, _ := os.ReadFile(filepath.Join(dest, ".gitlab-ci.yml"))
	if string(ci) != "public main\n" || m.Files != 3 {
		t.Fatalf("%q %+v", ci, m)
	}
	for _, p := range []string{".github/workflows/a.yml", "LICENSE"} {
		if _, err := os.Stat(filepath.Join(dest, p)); err != nil {
			t.Fatal(p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dest, "packaging/opencore")); !os.IsNotExist(err) {
		t.Fatal("overlay source exported")
	}
}

func TestExportBlocksRealSecretsAndLeftovers(t *testing.T) {
	repo, commit := gitRepo(t, map[string]string{
		ConfigPath: policy,
		"cfg.go":   "var k = \"ghp_ABCDEFGHIJKLMNOPQRSTUVWXYZ1234567890\"\n",
	})
	dest := filepath.Join(t.TempDir(), "out")
	m, err := Export(context.Background(), repo, commit, dest, nil)
	if !errors.Is(err, ErrBlocked) || len(m.Blocking) != 1 || m.Blocking[0].File != "cfg.go" {
		t.Fatalf("secret must block: %v %+v", err, m.Blocking)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("blocked export left a tree behind")
	}
	if _, err := Export(context.Background(), repo, strings.Repeat("0", 40), filepath.Join(t.TempDir(), "x"), nil); err == nil {
		t.Fatal("unknown commit exported")
	}
}

func TestAddressRulesExcludeGenericAddresses(t *testing.T) {
	var got []string
	for _, r := range addressRules([]string{"192.168.9.73", "127.0.0.1", "172.17.0.1", "100.64.10.20", "fd7a:115c:a1e0::1:2"}) {
		got = append(got, r.From)
	}
	want := []string{"192.168.9.73", "100.64.10.20", "fd7a:115c:a1e0::1:2"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestExcludedInFollowsCheckoutPolicy(t *testing.T) {
	dir := t.TempDir()
	if ExcludedIn(dir)("docs/history/a_test.go") {
		t.Fatal("no policy must exclude nothing")
	}
	if err := os.MkdirAll(filepath.Join(dir, ".mcpshka"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ConfigPath), []byte(`{"exclude":["docs/history","internal/secret_*_test.go"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ex := ExcludedIn(dir)
	if !ex("docs/history/a_test.go") || !ex("internal/secret_x_test.go") || ex("internal/a_test.go") {
		t.Fatal("policy not applied")
	}
}
