package brokerclient

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
)

const (
	sudoPath   = "/usr/bin/sudo"
	brokerPath = "/usr/local/libexec/mcpshka-broker"
	maxBytes   = 64 * 1024
)

func Enabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("MCPSHKA_PRIVILEGED_BROKER")))
	return v == "1" || v == "true" || v == "yes"
}

func Run(ctx context.Context, family string, args ...string) ([]byte, error) {
	if family != "systemctl" && family != "journalctl" && family != "docker" {
		return nil, errors.New("unsupported privileged broker family")
	}
	argv := []string{"-n", "--", brokerPath, family}
	argv = append(argv, args...)
	cmd := exec.CommandContext(ctx, sudoPath, argv...)
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
	}
	var out limitedBuffer
	out.limit = maxBytes
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if out.truncated && err == nil {
		err = errors.New("privileged broker client output exceeded limit")
	}
	return out.Bytes(), err
}

func Cap(data []byte, limit int) ([]byte, bool) {
	if limit < 0 {
		limit = 0
	}
	if len(data) <= limit {
		return append([]byte(nil), data...), false
	}
	return append([]byte(nil), data[:limit]...), true
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	if n > remaining {
		b.truncated = true
	}
	return n, nil
}

func (b *limitedBuffer) Bytes() []byte {
	return append([]byte(nil), b.buf.Bytes()...)
}
