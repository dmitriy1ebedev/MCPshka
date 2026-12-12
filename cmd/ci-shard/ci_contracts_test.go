package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRacePlan(t *testing.T) {
	var plan racePlan
	raw := []byte(`{"sites":{"a":{"suites":["race"]},"b":{"suites":["race","fuzz"]},"c":{"suites":["e2e"]}},"weights":{"m/x":70,"m/y":30,"m/z":20,"m/w":10,"m/v":10}}`)
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	packages := []string{"m/x", "m/y", "m/z", "m/w", "m/v", "m/new"}
	speeds, err := plan.speeds("race", "")
	if err != nil {
		t.Fatal(err)
	}
	out := assignPackages(packages, plan.Weights, speeds)
	all := append(slices.Clone(out["a"]), out["b"]...)
	slices.Sort(all)
	reversed := slices.Clone(packages)
	slices.Reverse(reversed)
	slices.Sort(packages)
	if !slices.Equal(all, packages) || !slices.Equal(out["b"], assignPackages(reversed, plan.Weights, speeds)["b"]) || len(out["c"]) != 0 {
		t.Fatal(out)
	}
	loads := map[string]float64{}
	for site, pkgs := range out {
		for _, pkg := range pkgs {
			w := plan.Weights[pkg]
			if pkg == "m/new" {
				w = 20
			}
			loads[site] += w
		}
	}
	if diff := loads["a"] - loads["b"]; diff < -10 || diff > 10 {
		t.Fatal(loads)
	}
	speeds, err = plan.speeds("race", "b")
	if err != nil {
		t.Fatal(err)
	}
	out = assignPackages(packages, plan.Weights, speeds)
	if !slices.Equal(out["b"], packages) || len(out["a"]) != 0 {
		t.Fatal(out)
	}
	if _, err := plan.speeds("race", "c"); err == nil {
		t.Fatal("accepted inactive suite")
	}
	out = assignPackages(packages, nil, map[string]float64{"a": 3, "b": 1})
	if len(out["a"]) <= len(out["b"]) {
		t.Fatal(out)
	}
}

func TestRepositoryCIContracts(t *testing.T) {
	read := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join("../..", p))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	raw := read(defaultPlan)
	var p racePlan
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		t.Fatal(err)
	}
	sites, err := p.speeds("race", "")
	if err != nil || len(sites) != 2 || sites["github"] <= 0 || sites["moshub"] <= 0 {
		t.Fatal(sites, err)
	}
	var gate struct{ Gate struct{ Site string } }
	if err := json.Unmarshal([]byte(raw), &gate); err != nil || gate.Gate.Site != "gitverse" {
		t.Fatal(gate, err)
	}
	for _, w := range p.Weights {
		if w <= 0 {
			t.Fatal("nonpositive weight")
		}
	}
	require := func(s string, substrings ...string) {
		t.Helper()
		for _, part := range substrings {
			if !strings.Contains(s, part) {
				t.Errorf("missing %q", part)
			}
		}
	}
	if _, err := os.Stat("../../.gitverse/workflows/moshub-ci-image.yml"); os.IsNotExist(err) {
		// The open-core projection excludes this private image workflow.
		return
	}
	mod := strings.Split(read("go.mod"), "\n")
	for _, line := range mod {
		if ver, ok := strings.CutPrefix(line, "go "); ok {
			require(read(".gitlab-ci.yml"), "MOSHUB_CI_IMAGE: golang:"+ver+"-trixie")
		}
	}
	require(read(".gitlab-ci.yml"), "image: $MOSHUB_CI_IMAGE", "if ! id moshub", `/^mcpshka-snapshots\/[0-9a-f]{40}$/`,
		"- when: never", "when: always", "tags: [appsechub]", "https://mirror.yandex.ru", "sqlite3", "runuser -u moshub -- go run ./cmd/ci-shard moshub")
	flow := read(".gitverse/workflows/moshub-ci-image.yml")
	trigger, _, _ := strings.Cut(flow, "jobs:")
	if strings.Contains(strings.ReplaceAll(trigger, "Never on mcpshka-snapshots", ""), "mcpshka-snapshots") {
		t.Fatal("CI image runs on snapshots")
	}
	require(flow, "secrets.MOSHUB_REGISTRY_TOKEN", "--password-stdin")
	require(read("packaging/moshub/ci-image/build.sh"), "${PLATFORMS:-linux/amd64}")
}

func TestMosHubIdentity(t *testing.T) {
	sha, tree := strings.Repeat("a", 40), strings.Repeat("b", 40)
	branch := "mcpshka-snapshots/" + sha
	msg := "Source-Commit: " + sha + "\nSource-Tree: " + tree + "\n"
	if got, err := mosIdentity(branch, msg, tree); got != sha || err != nil {
		t.Fatal(got, err)
	}
	for _, v := range [][3]string{{"main", msg, tree}, {branch, msg, sha}, {branch, msg + msg, tree}} {
		if _, err := mosIdentity(v[0], v[1], v[2]); err == nil {
			t.Fatal("invalid snapshot accepted")
		}
	}
}

func TestBuildTimeoutOptions(t *testing.T) {
	for _, tt := range []struct {
		args          []string
		seconds, code int
	}{
		{nil, 180, 0}, {[]string{"--timeout", "720"}, 720, 0}, {[]string{"--timeout", "0"}, 0, 2}, {[]string{"--timeout", "781"}, 0, 2},
	} {
		_, _, _, timeout, code := buildOptions(tt.args)
		if timeout != time.Duration(tt.seconds)*time.Second || code != tt.code {
			t.Fatal(tt, timeout, code)
		}
	}
}

func TestSourceHashBounds(t *testing.T) {
	data := bytes.Repeat([]byte("source-digest"), 200000)
	got, err := hashSourceFile(bytes.NewReader(data), int64(len(data)))
	if err != nil || got != sha256.Sum256(data) {
		t.Fatal(got, err)
	}
	for _, size := range []int64{5, maxSourceFile + 1} {
		if _, err := hashSourceFile(strings.NewReader("a"), size); err == nil {
			t.Fatalf("accepted size %d", size)
		}
	}
}

func TestStalledArchive(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := committedSource(ctx, dir)
	if err == nil || !strings.Contains(err.Error(), "git archive timeout") || time.Since(start) > 5*time.Second {
		t.Fatal(err)
	}
}

func TestCommittedSourceDigest(t *testing.T) {
	repo := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	put := func(path, data string) {
		t.Helper()
		dst := filepath.Join(repo, path)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	commit := func() {
		git("add", ".")
		git("-c", "user.name=CI", "-c", "user.email=ci@example.invalid", "commit", "-qm", "fixture")
	}
	digest := func() sourceIdentity {
		t.Helper()
		got, err := committedSource(context.Background(), repo)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	git("init", "-q")
	mod, code := "module example.com/fixture\n", strings.Repeat("data", 400000)
	put("go.mod", mod)
	put("internal/file.go", code)
	commit()
	first := digest()
	h := sha256.New()
	fmt.Fprintf(h, "mcpshka-release-source/v1\x00go.mod\x00%sinternal/file.go\x00%s", sha256Bytes(mod), sha256Bytes(code))
	if first.Digest != fmt.Sprintf("%x", h.Sum(nil)) || first.FileCount != 2 || first.TotalBytes != int64(len(mod)+len(code)) {
		t.Fatal(first)
	}
	put("README.md", "docs")
	commit()
	if digest() != first {
		t.Fatal("docs or history changed digest")
	}
	previous := first
	for _, p := range []string{".github/workflows/ci.yml", "skills/fixture/SKILL.md", "internal/file.go"} {
		put(p, "new content")
		if digest() != previous {
			t.Fatal("working tree changed digest")
		}
		commit()
		next := digest()
		if next.Digest == previous.Digest {
			t.Fatal("committed change ignored:", p)
		}
		previous = next
	}
}

func sha256Bytes(s string) []byte {
	sum := sha256.Sum256([]byte(s))
	return sum[:]
}
