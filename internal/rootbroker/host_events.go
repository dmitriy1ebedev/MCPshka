package rootbroker

import (
	"bufio"
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mcpshka/internal/hostdiag"
)

// HostEvents are the root-only log facts host_diagnose needs: kernel
// messages and sshd lines that explain OOM kills, hung tasks, thread
// exhaustion and dropped SSH sessions. Fixed commands, fixed 24 h window,
// bounded lines; the controller cannot read the kernel ring or sshd's journal.
type HostEvents struct {
	WindowHours int             `json:"window_hours"`
	Kernel      []string        `json:"kernel"`
	SSH         []string        `json:"ssh"`
	Truncated   bool            `json:"truncated"`
	Errors      []string        `json:"errors,omitempty"`
	CapturedAt  time.Time       `json:"captured_at"`
	Counts      hostdiag.Counts `json:"counts"`
}

const hostEventsMaxLines = 40

var (
	kernelEvent = regexp.MustCompile(`(?i)out of memory|oom[-_ ]kill|killed process|hung_task|blocked for more than|segfault|fork.*(failed|retry)|cgroup: fork rejected|resource temporarily unavailable|i/o error|watchdog|link is down`)
	sshEvent    = regexp.MustCompile(`(?i)broken pipe|connection reset|timeout|timed out|fork|resource temporarily unavailable|cannot allocate|disconnected from|connection closed`)
)

func classifyHostLine(c *hostdiag.Counts, line string, ssh bool) {
	l := strings.ToLower(line)
	if ssh {
		if strings.Contains(l, "broken pipe") || strings.Contains(l, "connection reset") || strings.Contains(l, "timeout") || strings.Contains(l, "timed out") {
			c.SSHDrop++
		}
		if strings.Contains(l, "fork") || strings.Contains(l, "resource temporarily unavailable") {
			c.ForkFailed++
		}
		return
	}
	switch {
	case strings.Contains(l, "out of memory") || strings.Contains(l, "killed process") || strings.Contains(l, "oom-kill") || strings.Contains(l, "oom_kill"):
		c.OOMKill++
	case strings.Contains(l, "hung_task") || strings.Contains(l, "blocked for more than"):
		c.HungTask++
	case strings.Contains(l, "segfault"):
		c.Segfault++
	case strings.Contains(l, "fork") || strings.Contains(l, "resource temporarily unavailable"):
		c.ForkFailed++
	case strings.Contains(l, "i/o error"):
		c.IOError++
	}
}

// filterHostLines keeps the last max matching lines and counts every match.
func filterHostLines(out string, re *regexp.Regexp, ssh bool, c *hostdiag.Counts) ([]string, bool) {
	var keep []string
	truncated := false
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		line := sc.Text()
		if !re.MatchString(line) {
			continue
		}
		classifyHostLine(c, line, ssh)
		if len(line) > 300 {
			line = line[:300]
		}
		keep = append(keep, line)
		if len(keep) > hostEventsMaxLines {
			keep, truncated = keep[1:], true
		}
	}
	return keep, truncated
}

func hostJournal(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/journalctl", append([]string{"--no-pager", "--output=short-iso", "--since=@" + strconv.FormatInt(time.Now().Add(-24*time.Hour).Unix(), 10)}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	out := &limitedBuffer{limit: 4 << 20}
	cmd.Stdout = out
	err := cmd.Run()
	return string(out.Bytes()), err
}

func hostEvents(ctx context.Context) HostEvents {
	ev := HostEvents{WindowHours: 24, Kernel: []string{}, SSH: []string{}, CapturedAt: time.Now().UTC()}
	if out, err := hostJournal(ctx, "-k"); err != nil {
		ev.Errors = append(ev.Errors, "kernel: "+tail(err.Error(), 120))
	} else {
		var t bool
		ev.Kernel, t = filterHostLines(out, kernelEvent, false, &ev.Counts)
		ev.Truncated = ev.Truncated || t
	}
	if out, err := hostJournal(ctx, "--unit=ssh.service"); err != nil {
		ev.Errors = append(ev.Errors, "ssh: "+tail(err.Error(), 120))
	} else {
		var t bool
		ev.SSH, t = filterHostLines(out, sshEvent, true, &ev.Counts)
		ev.Truncated = ev.Truncated || t
	}
	return ev
}
