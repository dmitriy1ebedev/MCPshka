// Package dockerapi reads Docker over the Engine API socket. The docker CLI
// is a 40 MB Go binary that also wakes containerd/runc helpers; the broker
// and homeguard ask the same few things every few seconds, which is what a
// host already short of memory can least afford (MCP-159, MCP-164). Callers
// fall back to the CLI whenever the socket does not answer.
package dockerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"
)

const maxBody = 1 << 20

// Socket is swapped by tests.
var Socket = "/run/docker.sock"

var client = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", Socket)
		},
		MaxIdleConns:    1,
		IdleConnTimeout: 2 * time.Minute,
	},
}

// ErrNotFound mirrors the CLI failing on a missing container.
var ErrNotFound = errors.New("docker: no such container")

// Get returns the body of one GET; a 404 is ErrNotFound.
func Get(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	switch {
	case err != nil:
		return nil, err
	case len(body) > maxBody:
		return nil, errors.New("docker: response too large")
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("docker: HTTP %d", resp.StatusCode)
	}
	return body, nil
}

var psArgs = []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}

// PS answers `docker ps -a --no-trunc --format {{json .}}` with the fields
// every reader uses — Image, Names, State and Docker's own human Status —
// in the CLI's order; ok=false (other args, dead socket) means: run the CLI.
func PS(ctx context.Context, args []string) ([]byte, bool) {
	if !slices.Equal(args, psArgs) {
		return nil, false
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	body, err := Get(c, "/containers/json?all=1")
	var list []struct {
		Names                []string
		Image, State, Status string
	}
	if err != nil || json.Unmarshal(body, &list) != nil {
		return nil, false
	}
	var out bytes.Buffer
	for _, ct := range list {
		names := make([]string, 0, len(ct.Names))
		for _, n := range ct.Names {
			names = append(names, strings.TrimPrefix(n, "/"))
		}
		row, err := json.Marshal(struct{ Image, Names, State, Status string }{ct.Image, strings.Join(names, ","), ct.State, ct.Status})
		if err != nil {
			return nil, false
		}
		out.Write(row)
		out.WriteByte('\n')
	}
	return out.Bytes(), true
}
