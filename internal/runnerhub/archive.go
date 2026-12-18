package runnerhub

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mcpshka/internal/sqlitecli"
)

// Profiles are the only commands a runner executes. A job never carries a
// free-form shell line: the brain picks a profile and, for tests, packages.
var Profiles = map[string]struct {
	Argv  []string
	Needs string
}{
	"go-test":  {[]string{"go", "test", "-count=1"}, "go sqlite3"},
	"go-vet":   {[]string{"go", "vet"}, "go"},
	"go-build": {[]string{"go", "build"}, "go"},
}

var (
	commitRE = regexp.MustCompile(`^[0-9a-f]{40}$`)
	pkgRE    = regexp.MustCompile(`^\./[A-Za-z0-9_./-]*$`)
)

// Plan validates a request and returns the job (without id or archive).
func Plan(project, commit, profile string, packages []string, timeout int) (Job, error) {
	p, ok := Profiles[profile]
	if !ok {
		return Job{}, fmt.Errorf("profile %q unknown; use go-test, go-vet or go-build", profile)
	}
	if !commitRE.MatchString(commit) {
		return Job{}, errors.New("commit must be a full 40-hex SHA (pin exactly what runs)")
	}
	if len(packages) == 0 {
		packages = []string{"./..."}
	}
	if len(packages) > 64 {
		return Job{}, errors.New("at most 64 packages")
	}
	for _, pkg := range packages {
		if !pkgRE.MatchString(pkg) || slices.Contains(strings.Split(pkg, "/"), "..") {
			return Job{}, fmt.Errorf("package %q: use ./path or ./path/...", pkg)
		}
	}
	if timeout <= 0 {
		timeout = 3600
	}
	timeout = min(timeout, 3*3600)
	argv := append(append([]string{}, p.Argv...), packages...)
	needs := strings.Fields(p.Needs)
	for _, need := range strings.Fields(projectNeeds(project)) {
		if !slices.Contains(needs, need) {
			needs = append(needs, need)
		}
	}
	return Job{Project: filepath.Clean(project), Commit: commit, Kind: profile, Argv: argv, Needs: strings.Join(needs, " "), Timeout: timeout}, nil
}

// projectNeeds reads the tools a project's tests need beyond its toolchain
// (.runner-needs, e.g. "sqlite3 pyyaml"): only a runner reporting all of
// them gets the job, the rest end NO_RUNNER → project_test on H96.
func projectNeeds(project string) string {
	raw, err := os.ReadFile(filepath.Join(project, ".runner-needs"))
	if err != nil || len(raw) > 256 {
		return ""
	}
	var out []string
	for _, f := range strings.Fields(string(raw)) {
		if capRE.MatchString(f) {
			out = append(out, f)
		}
	}
	return strings.Join(out, " ")
}

var capRE = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// NeedsMet reports whether caps carry every space-separated need.
func NeedsMet(needs string, caps map[string]string) bool {
	for _, n := range strings.Fields(needs) {
		if !needMet(n, caps) {
			return false
		}
	}
	return true
}

// Archive writes `git archive` of the pinned commit to BundlePath(id).
// The tree, not the commit: a commit adds a pax global header that runners
// before 0.19.6 refuse (29.11, GigaIDE).
func (h *Hub) Archive(ctx context.Context, j Job) error {
	if err := os.MkdirAll(filepath.Dir(h.BundlePath(j.ID)), 0o700); err != nil {
		return err
	}
	out := h.BundlePath(j.ID)
	cmd := exec.CommandContext(ctx, "git", "-C", j.Project, "archive", "--format=tar.gz", "-o", out, j.Commit+"^{tree}")
	if msg, err := cmd.CombinedOutput(); err != nil {
		_ = os.Remove(out)
		return fmt.Errorf("git archive %s: %v: %s", j.Commit[:12], err, strings.TrimSpace(string(msg)))
	}
	return nil
}

// gitSupported: MCPshka snapshot tests call git --no-lazy-fetch (2.44+); an
// older runner git fails them with exit 129 (07.12, GitVerse ubuntu-latest).
func gitSupported(version string) bool {
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return false
	}
	major, err1 := strconv.Atoi(parts[0])
	minor, err2 := strconv.Atoi(parts[1])
	return err1 == nil && err2 == nil && (major > 2 || major == 2 && minor >= 44)
}

//go:embed setup.sh
var setupScript string

// Setup is the one-line installer served at /runner/setup for origin.
func Setup(origin string) []byte {
	return []byte(strings.ReplaceAll(setupScript, "@ORIGIN@", strings.ReplaceAll(origin, "'", "'\"'\"'")))
}

func needMet(need string, caps map[string]string) bool {
	if need == "git" {
		return gitSupported(caps[need])
	}
	if need == "sqlite3" {
		version, ok := strings.CutSuffix(caps[need], "+fts5")
		return ok && sqlitecli.Supported(version)
	}
	return caps[need] != ""
}
