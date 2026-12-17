package releaseworker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"mcpshka/internal/releaseapply"
	"mcpshka/internal/transientunit"
)

// Dispatch runs the root worker in its own short unit and returns its report
// (or the saved result when the apply restarted the broker first).
func Dispatch(ctx context.Context, args []string, worker string) ([]byte, error) {
	version := args[0]
	unit := Unit(version) + "-stage"
	command := []string{"--unit=" + unit, "--collect", "--wait", "--pipe", "--quiet",
		"--property=Type=exec", "--property=User=root", "--property=Group=root", "--property=UMask=0077",
		"--property=RuntimeMaxSec=150s", "--property=MemoryMax=512M", "--property=CPUQuota=100%", "--property=TasksMax=32",
		"--property=Nice=5", "--property=RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"/usr/local/libexec/mcpshka-broker", worker}
	command = append(command, args...)
	child, cancel := context.WithTimeout(ctx, 170*time.Second)
	defer cancel()
	cmd := transientunit.CommandContext(child, "/usr/bin/systemd-run", command...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	out := &boundedBuffer{limit: 16 << 10}
	stderr := &boundedBuffer{limit: 4096}
	cmd.Stdout, cmd.Stderr = out, stderr
	started := time.Now()
	if err := cmd.Run(); err != nil || out.truncated || !json.Valid(out.Bytes()) {
		if raw, ok := releaseapply.Result(version, started); ok {
			return raw, nil // the apply restarted us before the pipe delivered
		}
		return nil, fmt.Errorf("release apply staging failed (%v), nothing installed unless %s exists; inspect unit %s: %.2048s", err, Unit(version), unit, bytes.TrimSpace(stderr.Bytes()))
	}
	return out.Bytes(), nil
}

type boundedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buf.Len(); len(p) > room {
		b.truncated = true
		if room > 0 {
			b.buf.Write(p[:room])
		}
	} else {
		b.buf.Write(p)
	}
	return len(p), nil
}

func (b *boundedBuffer) Bytes() []byte { return b.buf.Bytes() }
