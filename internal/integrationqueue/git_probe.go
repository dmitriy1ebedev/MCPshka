package integrationqueue

import (
	"context"
	"errors"
	"os/exec"
	"strings"
)

type gitProbeOutput struct {
	data     []byte
	overflow bool
}

func (b *gitProbeOutput) Write(p []byte) (int, error) {
	n := len(p)
	remaining := 32768 - len(b.data)
	if len(p) > remaining {
		b.overflow = true
		p = p[:remaining]
	}
	b.data = append(b.data, p...)
	return n, nil
}

func readGit(ctx context.Context, repo string, args ...string) (string, error) {
	fixed := []string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-C", repo}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append(fixed, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1"}
	var out gitProbeOutput
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if out.overflow {
		return "", errors.New("Git probe output exceeds 32 KiB")
	}
	return strings.TrimSpace(string(out.data)), err
}

func isAncestor(ctx context.Context, repo, ancestor, descendant string) (bool, error) {
	_, err := readGit(ctx, repo, "merge-base", "--is-ancestor", ancestor, descendant)
	if err == nil {
		return true, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}
