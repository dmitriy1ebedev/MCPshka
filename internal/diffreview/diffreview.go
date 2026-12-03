// Package diffreview is the release queue's quick look at a branch before
// the sealed test: it finds mistakes the compiler would only report 40
// minutes later (29.11: internal code imported a path that is not a package
// of the module, or that the open-core export leaves out).
package diffreview

import (
	"context"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os/exec"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Git runs one read-only git command in the repository.
type Git func(ctx context.Context, args ...string) ([]byte, error)

// Repo is the Git of a checkout at dir.
func Repo(dir string) Git {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "GIT_CONFIG_NOSYSTEM=1", "HOME=/nonexistent"}
		return cmd.Output()
	}
}

// maxFiles bounds one review; a larger diff is left to the sealed test.
const maxFiles = 400

// Review reports the imports of the Go files changed between base and commit
// that name no package of the module at commit, and the files the open-core
// export keeps that import a package it leaves out (excluded may be nil).
func Review(ctx context.Context, git Git, base, commit string, excluded func(rel string) bool) ([]string, error) {
	if excluded == nil {
		excluded = func(string) bool { return false }
	}
	mod, err := git(ctx, "show", commit+":go.mod")
	if err != nil {
		return nil, fmt.Errorf("go.mod at %s: %w", commit, err)
	}
	module := modulePath(string(mod))
	if module == "" {
		return nil, errors.New("go.mod names no module")
	}
	tree, err := git(ctx, "ls-tree", "-r", "--name-only", commit)
	if err != nil {
		return nil, err
	}
	// A package is a directory with a non-test Go file; it is excluded when
	// the export leaves out every one of them.
	kept := map[string]bool{}
	for _, f := range strings.Split(string(tree), "\n") {
		if strings.HasSuffix(f, ".go") && !strings.HasSuffix(f, "_test.go") {
			dir := path.Dir(f)
			kept[dir] = kept[dir] || !excluded(f)
		}
	}
	changed, err := git(ctx, "diff", "--name-only", "--diff-filter=AMR", base, commit, "--", "*.go")
	if err != nil {
		return nil, err
	}
	files := strings.Fields(string(changed))
	if len(files) > maxFiles {
		files = files[:maxFiles]
	}
	var findings []string
	for _, f := range files {
		src, err := git(ctx, "show", commit+":"+f)
		if err != nil {
			return nil, err
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), f, src, parser.ImportsOnly)
		if err != nil {
			findings = append(findings, f+": "+err.Error())
			continue
		}
		for _, spec := range parsed.Imports {
			imp, _ := strconv.Unquote(spec.Path.Value)
			rel, ok := strings.CutPrefix(imp, module+"/")
			if !ok {
				continue
			}
			open, exists := kept[rel]
			switch {
			case !exists:
				findings = append(findings, fmt.Sprintf("%s imports %s: no Go package there", f, imp))
			case !open && !excluded(f):
				findings = append(findings, fmt.Sprintf("%s imports %s, which the open-core export leaves out", f, imp))
			}
		}
	}
	sort.Strings(findings)
	return findings, nil
}

func modulePath(gomod string) string {
	for _, line := range strings.Split(gomod, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), "\"")
		}
	}
	return ""
}
