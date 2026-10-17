package brokerclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"time"

	"mcpshka/internal/rootbroker"
)

const maxBytes = 64 * 1024

var brokerSocketPath = rootbroker.DefaultSocketPath

func Enabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("MCPSHKA_PRIVILEGED_BROKER")))
	return v == "1" || v == "true" || v == "yes"
}

func Run(ctx context.Context, family string, args ...string) ([]byte, error) {
	switch family {
	case "systemctl", "journalctl", "docker", "docker-terminal", "systemd-run", "diag-traffic", "state-backup", "codex", "rescue", "rootledger-reap", "executor", "release-probe", "root-task", "passkey", "admin-session":
	default:
		return nil, errors.New("unsupported privileged broker family")
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", brokerSocketPath)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(35 * time.Second))
	}

	req := rootbroker.Request{Family: family, Args: append([]string(nil), args...)}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')
	if _, err := conn.Write(payload); err != nil {
		return nil, err
	}
	if unix, ok := conn.(*net.UnixConn); ok {
		_ = unix.CloseWrite()
	}

	raw, err := io.ReadAll(io.LimitReader(conn, rootbroker.MaxResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 || len(raw) > rootbroker.MaxResponseBytes {
		return nil, errors.New("invalid broker response size")
	}
	var resp rootbroker.Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, err
	}
	out, truncated := Cap(resp.Output, maxBytes)
	if truncated {
		return out, errors.New("privileged broker client output exceeded limit")
	}
	if !resp.OK {
		msg := strings.TrimSpace(resp.Error)
		if msg == "" {
			msg = "privileged broker request failed"
		}
		return out, errors.New(msg)
	}
	return out, nil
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
