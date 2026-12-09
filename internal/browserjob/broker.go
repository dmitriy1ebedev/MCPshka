package browserjob

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"mcpshka/internal/boundedbuf"
)

// RunBroker is the fixed browser-job family, after controller authentication.
func RunBroker(ctx context.Context, args []string, validateExecutable func(string) error) ([]byte, error) {
	// Binary-pair upgrades do not rewrite the base service unit. Keep
	// this state under its existing root-broker write grant.
	const authority = "/var/lib/mcpshka-executor"
	info, err := os.Lstat(authority)
	if err != nil {
		return nil, err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return nil, errors.New("unsafe browser broker authority directory")
	}
	transport := Transport{
		StateDir: authority + "/browser-jobs",
		Exec: func(ctx context.Context, bin string, argv ...string) ([]byte, error) {
			if bin == "/usr/bin/systemd-run" {
				if err := validateExecutable(WorkerExecutable); err != nil {
					return nil, err
				}
			}
			limit := 5 * time.Second
			if bin == "/usr/bin/systemctl" && len(argv) > 0 && argv[0] == "stop" {
				limit = 7 * time.Second
			}
			budget, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			cmd := exec.CommandContext(budget, bin, argv...)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "HOME=/nonexistent"}
			out := boundedbuf.Buffer{Limit: 8 << 10}
			cmd.Stdout = &out
			// Do not return or journal worker output through the broker.
			// An uncertain launch is fenced; bypass the generic launch
			// wrapper's automatic start retry, not any authorization.
			if err := cmd.Run(); err != nil {
				return nil, err
			}
			if out.Truncated() {
				return nil, errors.New("browser unit response exceeds limit")
			}
			return out.Bytes(), nil
		},
	}
	status, err := transport.Dispatch(ctx, args)
	if err != nil {
		return nil, err
	}
	return json.Marshal(status)
}
