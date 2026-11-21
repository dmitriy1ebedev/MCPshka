package brokerclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mcpshka/internal/hostload"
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
	case "lane", "process-signal", "storage", "health", "systemctl", "journalctl", "docker", "docker-terminal", "systemd-run", "diag-traffic", "state-backup", "codex", "rescue", "rootledger-reap", "executor", "release-probe", "release-apply-status", "root-task", "passkey", "admin-session", "historical-fence", "wifi-scan", "diag-observer", "docker-smoke", "approved-task", "ha-config", "smb-share-status", "agent-login", "executor-self-heal", "containers", "cleanup":
	default:
		return nil, errors.New("unsupported privileged broker family")
	}
	plannedRestart := family == "release-apply-status" || family == "admin-session" && len(args) == 7 && args[0] == "release-apply"
	path := brokerSocketPath
	b := breakerFor(path)
	if err := b.admit(path); err != nil {
		return nil, err
	}
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(defaultDeadline())
	}
	if err := b.acquire(ctx, deadline); err != nil {
		return nil, err
	}
	slow, released := false, false
	defer func() {
		if !released {
			b.release(slow)
		}
	}()
	dialer := net.Dialer{Timeout: 3 * time.Second}
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		if !plannedRestart && transportFailure(err) {
			b.fail("dial: " + err.Error())
		}
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)

	started := time.Now()
	req := brokerRequest{Family: family, Args: append([]string(nil), args...)}
	payload, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	payload = append(payload, '\n')
	if _, err := conn.Write(payload); err != nil {
		if !plannedRestart {
			b.fail("write: " + err.Error())
		}
		return nil, fmt.Errorf("%w (UNKNOWN effect: request may have been delivered; probe before any retry)", err)
	}
	if unix, ok := conn.(*net.UnixConn); ok {
		_ = unix.CloseWrite()
	}

	raw, err := io.ReadAll(io.LimitReader(conn, maxBrokerResponseBytes+1))
	if err != nil {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			slow = true // the broker took the request: busy, not down
		} else if !plannedRestart && transportFailure(err) {
			b.fail("no response: " + err.Error())
		}
		if family == "admin-session" && plannedRestart {
			b.release(slow)
			released = true
			return recoverReleaseApply(ctx, args[3], started)
		}
		return nil, fmt.Errorf("%w (UNKNOWN effect: response lost; probe before any retry)", err)
	}
	b.ok() // the broker answered: transport is healthy whatever the verdict
	if len(raw) == 0 {
		// The broker closed without answering — e.g. release_apply restarted
		// it mid-request (MCP-152, 0.9.4 installed fine). Not a verified
		// failure: the effect is unknown until probed.
		if family == "admin-session" && plannedRestart {
			b.release(slow)
			released = true
			return recoverReleaseApply(ctx, args[3], started)
		}
		return nil, errors.New("broker closed the connection without a response (UNKNOWN effect: response lost; probe before any retry)")
	}
	if len(raw) > maxBrokerResponseBytes {
		return nil, errors.New("invalid broker response size")
	}
	var resp brokerResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		if family == "admin-session" && plannedRestart {
			b.release(slow)
			released = true
			return recoverReleaseApply(ctx, args[3], started)
		}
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

// defaultDeadline is 35 s, stretched up to twice on an oversubscribed host.
func defaultDeadline() time.Duration {
	r := hostload.Read()
	f := min(max(r.Load1/float64(r.CPUs), 1), 2)
	return time.Duration(float64(35*time.Second) * f)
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
