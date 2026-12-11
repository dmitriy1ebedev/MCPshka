package transientunit

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"time"

	"mcpshka/internal/brokerwire"
	"mcpshka/internal/budget"
	"mcpshka/internal/failure"
)

const systemdRun = "/usr/bin/systemd-run"

type command struct {
	*exec.Cmd
	ctx context.Context
}

// CommandContext funnels the broker's validated launches through one retry
// policy. Other broker executables still use os/exec directly.
func CommandContext(ctx context.Context, name string, args ...string) *command {
	return &command{Cmd: exec.CommandContext(ctx, name, args...), ctx: ctx}
}

func (c *command) Run() error {
	if c.Path != systemdRun {
		return c.Cmd.Run()
	}
	var stdinOffset int64
	seeker, canRewind := c.Stdin.(io.Seeker)
	if canRewind {
		var err error
		stdinOffset, err = seeker.Seek(0, io.SeekCurrent)
		canRewind = err == nil
	}
	return launch(c.ctx, c.Args[1:], budget.Phase, func(args []string) (string, error) {
		cmd := exec.CommandContext(c.ctx, systemdRun, args...)
		cmd.Env = append(c.Environ(), "LC_ALL=C", "SYSTEMD_LOG_LEVEL=notice")
		cmd.Stdin, cmd.Stdout, cmd.WaitDelay = c.Stdin, c.Stdout, c.WaitDelay
		var stderr diagnostic
		cmd.Stderr = &stderr
		err := cmd.Run()
		return stderr.String(), err
	}, func(unit string, piped bool) bool {
		if c.Stdin != nil {
			if !canRewind {
				return false
			}
			if _, err := seeker.Seek(stdinOffset, io.SeekStart); err != nil {
				return false
			}
		}
		return prepareRetry(c.ctx, unit, piped)
	}, c.Stderr)
}

func (c *command) Output() ([]byte, error) {
	if c.Path != systemdRun {
		return c.Cmd.Output()
	}
	var out bytes.Buffer
	c.Stdout = &out
	return outAfter(&out, c.Run)
}

func (c *command) CombinedOutput() ([]byte, error) {
	if c.Path != systemdRun {
		return c.Cmd.CombinedOutput()
	}
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	return outAfter(&out, c.Run)
}

func outAfter(out *bytes.Buffer, run func() error) ([]byte, error) {
	err := run()
	return out.Bytes(), err
}

// A bounded prefix holds systemd diagnostics even when the caller discards
// stderr. Unit output can share this stream with systemd-run under --pipe.
type diagnostic struct{ bytes.Buffer }

func (d *diagnostic) Write(p []byte) (int, error) {
	n := min(len(p), (128<<10)-d.Len())
	_, _ = d.Buffer.Write(p[:n])
	return len(p), nil
}

func launch(ctx context.Context, args []string, phase func(time.Duration) time.Duration, run func([]string) (string, error), retry func(string, bool) bool, stderr io.Writer) error {
	opts := slices.IndexFunc(args, func(arg string) bool { return arg == "--" || !strings.HasPrefix(arg, "-") })
	if opts < 0 {
		opts = len(args)
	}
	execType, piped, waited := false, false, false
	const startProperty = "--property=TimeoutStartSec="
	var configured time.Duration
	var explicit bool
	unit := ""
	for _, arg := range args[:opts] {
		switch {
		case arg == "--property=Type=exec":
			execType = true
		case arg == "--pipe" || arg == "--pty":
			piped = true
		case arg == "--wait":
			waited = true
		case strings.HasPrefix(arg, "--unit="):
			unit = strings.TrimPrefix(arg, "--unit=")
			if !strings.HasSuffix(unit, ".service") {
				unit += ".service"
			}
		case strings.HasPrefix(arg, startProperty):
			explicit = true
			configured, _ = time.ParseDuration(strings.TrimPrefix(arg, startProperty))
		}
	}
	nextArgs := func(retry bool) []string {
		if !execType {
			return args // A oneshot may perform effects during activation.
		}
		// MCP-304: under swap execve of the 30 MB broker took 6+ s on H96
		// (27.11 cluster; 01.12 storage-request, state-backup worker).
		bound := phase(5 * time.Second)
		if retry {
			bound = phase(15 * time.Second)
		}
		if configured > 0 {
			bound = min(bound, configured)
		}
		if deadline, ok := ctx.Deadline(); ok {
			bound = min(bound, time.Until(deadline)-time.Second)
		}
		adaptive := bound >= time.Millisecond && (!explicit || configured > 0)
		out := make([]string, 0, len(args)+1)
		for _, arg := range args[:opts] {
			// Type=exec waits only for execve. Even detached workers need the
			// start receipt. Quiet mode suppresses systemd's failure reason.
			if arg != "--no-block" && arg != "--quiet" && !(adaptive && strings.HasPrefix(arg, startProperty)) {
				out = append(out, arg)
			}
		}
		if adaptive {
			out = append(out, fmt.Sprintf("%s%dms", startProperty, bound.Milliseconds()))
		}
		return append(out, args[opts:]...)
	}
	for attempt := 0; ; attempt++ {
		msg, err := run(nextArgs(attempt != 0))
		timedOut := err != nil && startTimeout(msg, unit)
		if timedOut && attempt == 0 && execType && unit != "" && ctx.Err() == nil && retry(unit, piped) {
			continue
		}
		if stderr != nil {
			_, _ = io.WriteString(stderr, msg)
		}
		if timedOut || (err != nil && execType && !waited && !piped && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
			return failure.NewHold(failure.FencedUnknown, brokerwire.SystemdStartTimeout, "transientunit.launch", "systemd unit start timed out; inspect unit before another dispatch", err)
		}
		if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return failure.NewHold(failure.FencedUnknown, brokerwire.SystemdResultUnverified, "transientunit.launch", "systemd-run deadline before confirmed outcome", err)
		}
		return err
	}
}

func startTimeout(msg, unit string) bool {
	for line := range strings.SplitSeq(msg, "\n") {
		if line == "start operation timed out" || (strings.HasPrefix(line, "Failed to start ") && strings.Contains(line, "start operation timed out")) {
			return true
		}
		if unit != "" && (line == "Job for "+unit+" timed out." || line == "Job for "+unit+" failed because a timeout was exceeded.") {
			return true
		}
	}
	return false
}

// A transport timeout cannot prove the service never started. Check the same
// unit identity, and never replay a command whose unit reached active state.
func prepareRetry(ctx context.Context, unit string, piped bool) bool {
	probe, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	show := func() string {
		raw, _ := exec.CommandContext(probe, "/usr/bin/systemctl", "show", "--property=LoadState,ActiveState,Result,ActiveEnterTimestampMonotonic", "--", unit).Output()
		return "\n" + string(raw) + "\n"
	}
	state := show()
	if strings.Contains(state, "\nLoadState=not-found\n") {
		return !piped // With --pipe the worker can write to the diagnostic stream.
	}
	if !failedBeforeActive(state) {
		return false
	}
	if exec.CommandContext(probe, "/usr/bin/systemctl", "reset-failed", "--", unit).Run() != nil {
		return false
	}
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if strings.Contains(show(), "\nLoadState=not-found\n") {
			return ctx.Err() == nil
		}
		select {
		case <-tick.C:
		case <-probe.Done():
			return false
		}
	}
}

func failedBeforeActive(state string) bool {
	return strings.Contains(state, "\nActiveState=failed\n") &&
		strings.Contains(state, "\nResult=timeout\n") &&
		strings.Contains(state, "\nActiveEnterTimestampMonotonic=0\n")
}
