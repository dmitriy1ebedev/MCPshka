package brokerclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"time"
)

const maxBytes = 64 * 1024

// The broker wire protocol is mirrored here without a dependency on rootbroker.
const maxBrokerResponseBytes = 128 * 1024

type brokerRequest struct {
	Family string   `json:"family"`
	Args   []string `json:"args"`
}
type brokerResponse struct {
	OK     bool   `json:"ok"`
	Output []byte `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

var brokerSocketPath = "/run/mcpshka-broker/broker.sock"

func Enabled() bool {
	v := strings.ToLower(strings.TrimSpace(os.Getenv("MCPSHKA_PRIVILEGED_BROKER")))
	return v == "1" || v == "true" || v == "yes"
}

func Run(ctx context.Context, family string, args ...string) ([]byte, error) {
	switch family {
	case "storage", "health", "systemctl", "journalctl", "docker", "docker-terminal", "systemd-run", "diag-traffic", "state-backup", "codex", "rescue", "rootledger-reap", "executor", "release-probe", "root-task", "passkey", "admin-session", "historical-fence", "wifi-scan", "docker-smoke", "approved-task", "ha-config", "agent-login", "executor-self-heal":
	default:
		return nil, errors.New("unsupported privileged broker family")
	}
	path := brokerSocketPath
	b := breakerFor(path)
	if err := b.admit(path); err != nil {
		return nil, err
	}
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		if transportFailure(err) {
			b.fail("dial: " + err.Error())
		}
		return nil, err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(35 * time.Second))
	}

	req := brokerRequest{Family: family, Args: append([]string(nil), args...)}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')
	if _, err := conn.Write(payload); err != nil {
		b.fail("write: " + err.Error())
		return nil, fmt.Errorf("%w (UNKNOWN effect: request may have been delivered; probe before any retry)", err)
	}
	if unix, ok := conn.(*net.UnixConn); ok {
		_ = unix.CloseWrite()
	}

	raw, err := io.ReadAll(io.LimitReader(conn, maxBrokerResponseBytes+1))
	if err != nil {
		if transportFailure(err) {
			b.fail("no response: " + err.Error())
		}
		return nil, fmt.Errorf("%w (UNKNOWN effect: response lost; probe before any retry)", err)
	}
	b.ok() // the broker answered: transport is healthy whatever the verdict
	if len(raw) == 0 || len(raw) > maxBrokerResponseBytes {
		return nil, errors.New("invalid broker response size")
	}
	var resp brokerResponse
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
