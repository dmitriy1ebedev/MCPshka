package main

import (
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

const defaultBuildTimeout = 180

var machines = map[string]elf.Machine{"arm64": elf.EM_AARCH64, "amd64": elf.EM_X86_64}

type buildArtifact struct {
	Arch    string      `json:"arch"`
	Machine elf.Machine `json:"elf_machine"`
	SHA256  string      `json:"sha256"`
	Size    int64       `json:"size_bytes"`
}

func inspectBuild(target, arch string) (buildArtifact, error) {
	f, err := os.Open(target)
	if err != nil {
		return buildArtifact{}, err
	}
	defer f.Close()
	head, err := elf.NewFile(f)
	if err != nil {
		return buildArtifact{}, err
	}
	if head.Class != elf.ELFCLASS64 || head.Machine != machines[arch] {
		return buildArtifact{}, fmt.Errorf("%s unexpected ELF class or machine: %s %s", arch, head.Class, head.Machine)
	}
	h := sha256.New()
	size, err := io.Copy(h, f)
	if err != nil {
		return buildArtifact{}, err
	}
	return buildArtifact{arch, head.Machine, hex.EncodeToString(h.Sum(nil)), size}, nil
}
func buildOne(root, output, arch string, timeout time.Duration) (buildArtifact, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	target := filepath.Join(output, "mcpshka-linux-"+arch)
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-buildvcs=false", "-o", target, "./cmd/mcpshka")
	cmd.Dir = root
	cmd.Env = append(cmd.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0", "GOMAXPROCS=2")
	raw, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return buildArtifact{}, fmt.Errorf("%s build: %w", arch, ctx.Err())
		}
		if exit, ok := err.(*exec.ExitError); ok && len(exit.Stderr) > 0 {
			raw = exit.Stderr
		}
		if len(raw) > 4096 {
			raw = raw[len(raw)-4096:]
		}
		return buildArtifact{}, fmt.Errorf("%s build failed: %w: %s", arch, err, raw)
	}
	return inspectBuild(target, arch)
}
func buildOptions(args []string) (root, output, arch string, timeout time.Duration, code int) {
	f := flag.NewFlagSet("build-matrix", flag.ContinueOnError)
	f.StringVar(&root, "root", ".", "repository root")
	f.StringVar(&output, "output-dir", "", "retain artifacts in this directory")
	f.StringVar(&arch, "arch", "all", "all, arm64 or amd64")
	seconds := f.Int("timeout", defaultBuildTimeout, "per-architecture build timeout, in seconds")
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return "", "", "", 0, 0
		}
		return "", "", "", 0, 2
	}
	if f.NArg() != 0 || *seconds < 1 || *seconds > 780 || arch != "all" && machines[arch] == 0 {
		f.Usage()
		return "", "", "", 0, 2
	}
	return root, output, arch, time.Duration(*seconds) * time.Second, 0
}
func buildMatrix(root, output, arch string, timeout time.Duration) error {
	info, err := os.Stat(filepath.Join(root, "go.mod"))
	if err != nil || !info.Mode().IsRegular() {
		return fmt.Errorf("go.mod not found under %s", root)
	}
	retain := output != ""
	if retain {
		output, err = filepath.Abs(output)
		if err == nil {
			err = os.MkdirAll(output, 0755)
		}
	} else {
		output, err = os.MkdirTemp("", "mcpshka-build-matrix-")
		if err == nil {
			defer os.RemoveAll(output)
		}
	}
	if err != nil {
		return err
	}
	arches := []string{arch}
	if arch == "all" {
		arches = []string{"arm64", "amd64"}
	}
	artifacts := make([]buildArtifact, 0, len(arches))
	for _, a := range arches {
		artifact, err := buildOne(root, output, a, timeout)
		if err != nil {
			return err
		}
		artifacts = append(artifacts, artifact)
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]any{
		"schema": "mcpshka.build-matrix/v1", "ok": true, "goos": "linux", "builds": artifacts, "artifacts_retained": retain,
	})
}
func runBuildMatrix(args []string) int {
	root, output, arch, timeout, code := buildOptions(args)
	if timeout == 0 {
		return code
	}
	if err := buildMatrix(root, output, arch, timeout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
