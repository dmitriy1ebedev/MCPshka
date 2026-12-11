package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var (
	mosBranch = regexp.MustCompile("^mcpshka-snapshots/([0-9a-f]{40})$")
	mosSource = regexp.MustCompile("(?m)^Source-Commit: ([0-9a-f]{40})$")
	mosTree   = regexp.MustCompile("(?m)^Source-Tree: ([0-9a-f]{40})$")
)

func mosIdentity(branch, message, tree string) (string, error) {
	b := mosBranch.FindStringSubmatch(branch)
	s := mosSource.FindAllStringSubmatch(message, -1)
	t := mosTree.FindAllStringSubmatch(message, -1)
	if len(b) == 0 || len(s) != 1 || len(t) != 1 || s[0][1] != b[1] || t[0][1] != tree {
		return "", errors.New("snapshot identity mismatch")
	}
	return b[1], nil
}
func mosGit(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "git", args...).Output()
	return strings.TrimSpace(string(raw)), err
}
func mosSnapshot() (string, string, error) {
	tree, err := mosGit("rev-parse", "HEAD^{tree}")
	if err != nil {
		return "", "", err
	}
	message, err := mosGit("show", "-s", "--format=%B")
	if err != nil {
		return "", "", err
	}
	sha, err := mosIdentity(os.Getenv("CI_COMMIT_BRANCH"), message, tree)
	if err != nil {
		return "", "", err
	}
	parents, err := mosGit("rev-list", "--parents", "-n", "1", "HEAD")
	if err != nil {
		return "", "", err
	}
	if len(strings.Fields(parents)) != 1 {
		return "", "", errors.New("snapshot has parents")
	}
	return sha, tree, nil
}
func mosChecks(parent context.Context, source, tree, output, sites string) (int, error) {
	started := time.Now()
	ctx, cancel := context.WithTimeout(parent, 300*time.Second)
	assignment, _, err := packagePlan(ctx, defaultPlan, "race", sites)
	deadline := ctx.Err()
	cancel()
	packages := relativePackages(assignment["moshub"])
	code := 0
	switch {
	case deadline != nil:
		code = 124
	case err != nil:
		code = 1
	case len(packages) > 0:
		ctx, cancel := context.WithTimeout(parent, 1500*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "go", append([]string{"test", "-race", "-count=1", "-p", "2"}, packages...)...)
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		if err := cmd.Run(); err != nil {
			var exit *exec.ExitError
			switch {
			case ctx.Err() != nil:
				code = 124
			case errors.As(err, &exit):
				code = exit.ExitCode()
				if code < 0 {
					code = signalExitCode(exit)
				}
			default:
				code = 1
			}
		}
	}
	state := "passed"
	if code != 0 {
		state = "failed"
	}
	report := map[string]any{
		"schema": "mcpshka.cloud-results/v1", "provider": "moshub", "source_sha": source, "tree": tree,
		"state": state, "planned_checks": 1, "observed_checks": 1, "suite": "race", "shard_sites": sites,
		"packages": packages, "exit_codes": []int{code}, "seconds": time.Since(started).Seconds(),
		"failed_tests": []string{}, "trust": "UNTRUSTED", "deploy_authorized": false,
	}
	raw, err := json.Marshal(report)
	if err != nil {
		return 1, err
	}
	if err = os.WriteFile(filepath.Join(output, "summary.json"), append(raw, '\n'), 0644); err != nil {
		return 1, err
	}
	if code != 0 {
		return 1, nil
	}
	return 0, nil
}
func signalExitCode(exit *exec.ExitError) int {
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return -int(status.Signal())
	}
	return -1
}
func runMosHub() int {
	sha, tree, err := mosSnapshot()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	const output = "moshub-results"
	if err = os.MkdirAll(output, 0755); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	sites := os.Getenv("SHARD_SITES")
	if sites == "" {
		sites = "github,moshub"
	}
	code, err := mosChecks(context.Background(), sha, tree, output, sites)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	return code
}
