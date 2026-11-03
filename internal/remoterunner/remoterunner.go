// Package remoterunner sends a full Go test of a committed snapshot to the
// owner's laptop runner over SSH-over-Tailscale and falls back to H96's
// bounded queue when the laptop is offline (MCP-109). The receipt names the
// target either way, so a result is never ambiguous about where it ran.
package remoterunner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"time"
)

type Config struct {
	Host    string // Tailscale address
	Port    int
	User    string
	KeyPath string
}

// Laptop is the WSL2 runner prepared by lane-runner.ps1 (KB laptop-tailscale-build-runner-20261102).
var Laptop = Config{Host: "100.122.117.16", Port: 2222, User: "runner", KeyPath: "/var/lib/mcpshka/ssh/laptop-runner"}

const (
	TargetLaptop = "laptop"
	TargetH96    = "h96"
)

type Decision struct {
	Target string `json:"target"`
	Reason string `json:"reason"`
	// Args run ssh with the snapshot streamed on stdin (git archive SHA).
	Args []string `json:"args,omitempty"`
}

var sha = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Dial is swappable in tests.
var Dial = func(ctx context.Context, addr string) error {
	d := net.Dialer{Timeout: 3 * time.Second}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err == nil {
		c.Close()
	}
	return err
}

// Choose probes the runner once and returns where the test runs.
func Choose(ctx context.Context, c Config, commit string) (Decision, error) {
	if !sha.MatchString(commit) {
		return Decision{}, errors.New("commit must be a full 40-hex SHA of a committed snapshot")
	}
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	if err := Dial(ctx, addr); err != nil {
		return Decision{Target: TargetH96, Reason: "laptop runner offline (" + err.Error() + "): fall back to the H96 bounded queue with targeted packages"}, nil
	}
	dir := "~/r-" + commit[:12]
	remote := fmt.Sprintf("set -e; umask 022; rm -rf %[1]s; mkdir -p %[1]s; tar -x -C %[1]s; cd %[1]s; set +e; export PATH=/usr/local/go/bin:$PATH; go vet ./... && go test -count=1 -p 6 ./...; rc=$?; cd; rm -rf %[1]s; exit $rc", dir)
	return Decision{Target: TargetLaptop, Reason: "laptop runner reachable at " + addr,
		Args: []string{"-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ServerAliveInterval=30", "-i", c.KeyPath, "-p", strconv.Itoa(c.Port), c.User + "@" + c.Host, remote}}, nil
}
