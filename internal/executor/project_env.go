package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"
)

// A project's dependencies (Python requirements, an npm lockfile) live outside
// its commit. MCPshka builds them itself — no per-project lists: the root
// constructor derives the environment from the commit's dependency files, the
// worker builds it once in a networked sandbox into a cache keyed by those
// files, and the offline test sandbox sees it read-only at /env.

// EnvRoot holds built environments, one directory per key.
const EnvRoot = AuthorityRoot + "/envs"

// EnvMount is where a suite sees its environment.
const EnvMount = "/env"

const envReady = ".mcpshka-env-ready"

// EnvSpec describes how to build one environment.
type EnvSpec struct {
	Kind    string   `json:"kind"` // python, node
	Key     string   `json:"key"`
	Files   []string `json:"files"`
	Command []string `json:"command"`
}

var (
	requirementsFile = regexp.MustCompile(`^requirements[A-Za-z0-9._-]{0,64}\.txt$`)
	envKeyPattern    = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// envCommand is the only command an environment build may run.
func envCommand(kind string, files []string) []string {
	switch kind {
	case "python":
		cmd := "python3 -m venv " + EnvMount + " && " + EnvMount + "/bin/pip install --no-input --disable-pip-version-check --no-cache-dir"
		for _, f := range files {
			cmd += " -r /workspace/" + f
		}
		return []string{"/bin/sh", "-ec", cmd}
	case "node":
		return []string{"/bin/sh", "-ec", "cp /workspace/package.json /workspace/package-lock.json " + EnvMount + "/ && cd " + EnvMount + " && npm ci --ignore-scripts --no-audit --no-fund"}
	}
	return nil
}

func (e *EnvSpec) valid() bool {
	if e == nil {
		return true
	}
	if !envKeyPattern.MatchString(e.Key) || len(e.Files) == 0 || len(e.Files) > 8 {
		return false
	}
	for _, f := range e.Files {
		switch e.Kind {
		case "python":
			if !requirementsFile.MatchString(f) {
				return false
			}
		case "node":
			if f != "package.json" && f != "package-lock.json" {
				return false
			}
		default:
			return false
		}
	}
	want := envCommand(e.Kind, e.Files)
	if len(want) != len(e.Command) {
		return false
	}
	for i := range want {
		if want[i] != e.Command[i] {
			return false
		}
	}
	return true
}

// detectEnv derives the environment of a commit from its root-level
// dependency files (as listed by ls-tree) and their blob contents.
func detectEnv(ctx context.Context, repo, commit string) (*EnvSpec, error) {
	list, err := gitSnapshotRead(ctx, repo, "ls-tree", commit)
	if err != nil {
		return nil, ErrHold
	}
	blobs := map[string]string{}
	for _, line := range strings.Split(string(list), "\n") {
		meta, name, ok := strings.Cut(line, "\t")
		f := strings.Fields(meta)
		if ok && len(f) == 3 && f[1] == "blob" {
			blobs[name] = f[2]
		}
	}
	var spec EnvSpec
	switch {
	case blobs["package-lock.json"] != "" && blobs["package.json"] != "":
		spec.Kind, spec.Files = "node", []string{"package.json", "package-lock.json"}
	default:
		for name := range blobs {
			if requirementsFile.MatchString(name) {
				spec.Files = append(spec.Files, name)
			}
		}
		if len(spec.Files) == 0 {
			return nil, nil
		}
		sort.Strings(spec.Files)
		if len(spec.Files) > 8 {
			spec.Files = spec.Files[:8]
		}
		spec.Kind = "python"
	}
	h := sha256.New()
	h.Write([]byte(spec.Kind + "\n" + envToolVersion(spec.Kind) + "\n"))
	for _, f := range spec.Files {
		h.Write([]byte(f + "\x00" + blobs[f] + "\n"))
	}
	spec.Key = hex.EncodeToString(h.Sum(nil))[:32]
	spec.Command = envCommand(spec.Kind, spec.Files)
	return &spec, nil
}

// envToolVersion binds the cache to the host interpreter that builds it.
func envToolVersion(kind string) string {
	bin := "/usr/bin/python3"
	if kind == "node" {
		bin = "/usr/bin/node"
	}
	out, err := exec.Command(bin, "--version").CombinedOutput()
	if err != nil {
		return "unavailable"
	}
	return strings.TrimSpace(string(out))
}

// envReadyDir returns the built environment directory if it is complete.
func envReadyDir(key string) (string, bool) {
	if !envKeyPattern.MatchString(key) {
		return "", false
	}
	dir := filepath.Join(EnvRoot, key)
	info, err := os.Lstat(filepath.Join(dir, envReady))
	return dir, err == nil && info.Mode().IsRegular()
}

// prepareEnvBuild creates the private partial directory the guest fills.
func prepareEnvBuild(key string) (string, error) {
	if !envKeyPattern.MatchString(key) {
		return "", ErrHold
	}
	if err := os.MkdirAll(EnvRoot, 0711); err != nil {
		return "", err
	}
	partial := filepath.Join(EnvRoot, key+".partial")
	_ = os.RemoveAll(partial) // a crashed earlier build is never trusted
	if err := os.Mkdir(partial, 0700); err != nil {
		return "", err
	}
	if err := os.Chown(partial, 994, 994); err != nil {
		return "", err
	}
	return partial, nil
}

// sealEnvBuild publishes a successful build atomically.
func sealEnvBuild(key string) (string, error) {
	partial := filepath.Join(EnvRoot, key+".partial")
	final := filepath.Join(EnvRoot, key)
	if err := os.WriteFile(filepath.Join(partial, envReady), []byte(key+"\n"), 0444); err != nil {
		return "", err
	}
	if err := os.Rename(partial, final); err != nil {
		return "", errors.Join(err, os.RemoveAll(partial))
	}
	_ = os.Chmod(final, 0755)
	return final, nil
}

// envBuildArgs is the networked build sandbox: the commit tree read-only at
// /workspace (fd 3), the partial environment writable at /env (fd 4), DNS and
// CA certificates, no other host state.
func envBuildArgs(e *EnvSpec) []string {
	args := []string{"--unshare-all", "--share-net", "--cap-drop", "ALL", "--die-with-parent", "--new-session", "--clearenv",
		"--ro-bind", "/usr", "/usr", "--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib", "--symlink", "usr/lib64", "/lib64",
		"--ro-bind", "/etc/ld.so.cache", "/etc/ld.so.cache", "--ro-bind-try", "/etc/resolv.conf", "/etc/resolv.conf",
		"--ro-bind-try", "/etc/ssl", "/etc/ssl", "--ro-bind-try", "/etc/ca-certificates", "/etc/ca-certificates",
		"--proc", "/proc", "--dev", "/dev", "--size", "268435456", "--tmpfs", "/tmp",
		"--ro-bind-fd", "3", "/workspace", "--bind-fd", "4", EnvMount, "--chdir", "/workspace",
		"--setenv", "PATH", "/usr/bin:/bin", "--setenv", "HOME", "/tmp", "--setenv", "LANG", "C.UTF-8", "--setenv", "TMPDIR", "/tmp", "--"}
	return append(args, e.Command...)
}

// ensureProjectEnv returns a read-only descriptor of the built environment,
// building it first in the networked sandbox when the cache lacks it. Build
// output goes to out so a failure explains itself.
func ensureProjectEnv(ctx context.Context, e *EnvSpec, workspace *os.File, out io.Writer) (*os.File, error) {
	dir, ready := envReadyDir(e.Key)
	if !ready {
		partial, err := prepareEnvBuild(e.Key)
		if err != nil {
			return nil, err
		}
		pf, err := os.OpenFile(partial, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		fmt.Fprintf(out, "[mcpshka] building %s environment %s from %s\n", e.Kind, e.Key, strings.Join(e.Files, ", "))
		bctx, cancel := context.WithTimeout(ctx, envBuildTimeout)
		cmd := exec.CommandContext(bctx, "/usr/bin/bwrap", envBuildArgs(e)...)
		cmd.Dir = "/"
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C"}
		cmd.ExtraFiles = []*os.File{workspace, pf}
		cmd.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: 994, Gid: 994}}
		cmd.Stdout, cmd.Stderr = out, out
		cmd.WaitDelay = 3 * time.Second
		runErr := cmd.Run()
		cancel()
		pf.Close()
		if runErr != nil {
			_ = os.RemoveAll(partial)
			return nil, fmt.Errorf("%s environment build: %w", e.Kind, runErr)
		}
		if dir, err = sealEnvBuild(e.Key); err != nil {
			return nil, err
		}
		fmt.Fprintf(out, "[mcpshka] environment %s ready\n", e.Key)
	} else {
		fmt.Fprintf(out, "[mcpshka] using cached %s environment %s\n", e.Kind, e.Key)
	}
	return os.OpenFile(dir, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC, 0)
}

// envBuildTimeout bounds one dependency install.
const envBuildTimeout = 15 * time.Minute
