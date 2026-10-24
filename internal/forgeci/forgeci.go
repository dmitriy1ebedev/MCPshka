// Package forgeci publishes immutable snapshots of a commit to the
// interchangeable CI sites (GitVerse, MosHub, SourceCraft, GitFlic) and reads
// their CI state. It is the native
// entry point behind the forge_ci tool: interpreters are not admitted as jobs,
// so the fixed packaging scripts run only through this argv allowlist.
package forgeci

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"regexp"
	"time"
)

const (
	Command  = "/usr/local/bin/mcpshka"
	Sub      = "forge-ci"
	Root     = "/root/repos/mcpshka"
	maxOut   = 16384
	deadline = 90 * time.Second
)

var (
	shaRE     = regexp.MustCompile(`^[a-f0-9]{40}$`)
	Providers = []string{"gitverse", "moshub", "sourcecraft", "gitflic"}
	Modes     = []string{"plan", "publish", "status", "mirror", "rerun"}
)

// Argv returns the fixed interpreter argv for provider/mode/commit. Scripts
// always come from the main checkout, never from a caller-chosen worktree.
func Argv(provider, mode, commit string) ([]string, error) {
	if !shaRE.MatchString(commit) {
		return nil, errors.New("commit must be a full lowercase 40-hex SHA")
	}
	py := func(script string, rest ...string) []string {
		return append([]string{"python3", "-I", "-B", Root + "/packaging/" + script}, rest...)
	}
	switch provider + "/" + mode {
	case "gitverse/plan", "gitverse/publish":
		return py("gitverse/snapshot_immutable.py", mode, "--commit", commit), nil
	case "gitverse/mirror":
		return py("gitverse/mirror_main.py", "publish", "--commit", commit), nil
	case "gitverse/rerun":
		return py("gitverse/ci_rerun.py", "--commit", commit), nil
	case "gitverse/status":
		return py("gitverse/ci_status.py", "--branch", "mcpshka-snapshots/"+commit), nil
	case "moshub/plan", "moshub/publish":
		return py("moshub/snapshot.py", mode, "--commit", commit), nil
	case "moshub/status":
		return py("moshub/ci_status.py", commit), nil
	case "sourcecraft/plan", "sourcecraft/publish", "sourcecraft/status", "sourcecraft/mirror",
		"gitflic/plan", "gitflic/publish", "gitflic/status":
		return py("forges/extra_forge.py", provider, mode, "--commit", commit), nil
	}
	return nil, errors.New("provider must be gitverse, moshub, sourcecraft or gitflic and mode plan, publish or status (mirror: gitverse, sourcecraft; rerun: gitverse)")
}

// Run executes one script and returns its bounded JSON stdout and exit code.
// Scripts print only reason codes on failure; stderr is discarded because Git
// and HTTP errors may carry remote URLs.
func Run(ctx context.Context, provider, mode, commit string) ([]byte, int, error) {
	argv, err := Argv(provider, mode, commit)
	if err != nil {
		return nil, 2, err
	}
	ctx, cancel := context.WithTimeout(ctx, deadline)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = Root
	var out bytes.Buffer
	cmd.Stdout = &limited{buf: &out}
	err = cmd.Run()
	code := 0
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		code = exit.ExitCode()
	} else if err != nil {
		return nil, 2, errors.New("forge script did not run")
	}
	if out.Len() > maxOut {
		return nil, 2, errors.New("forge script output exceeds budget")
	}
	return bytes.TrimSpace(out.Bytes()), code, nil
}

type limited struct{ buf *bytes.Buffer }

func (l *limited) Write(p []byte) (int, error) {
	if room := maxOut + 1 - l.buf.Len(); room > 0 {
		if len(p) > room {
			l.buf.Write(p[:room])
		} else {
			l.buf.Write(p)
		}
	}
	return len(p), nil
}
