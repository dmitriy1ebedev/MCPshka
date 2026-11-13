package homeguard

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

// The guard asks Docker the same three things every minute; the docker CLI
// is a 40 MB Go binary that also wakes containerd/runc helpers, which is
// what a host already short of memory can least afford (MCP-159, MCP-164).
// These queries go to the Engine API socket instead; anything else, or a
// socket that does not answer, still runs the CLI.

const (
	idTemplate     = "{{.Id}}"
	statusTemplate = "{{.State.Status}} {{if .State.Health}}{{.State.Health.Status}}{{end}}"
	maxEngineBody  = 1 << 20
)

var (
	dockerSocket = "/run/docker.sock"
	containerRE  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	engineNow    = time.Now
)

var engine = &http.Client{
	Timeout: 10 * time.Second,
	Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", dockerSocket)
		},
		MaxIdleConns:    1,
		IdleConnTimeout: 2 * time.Minute,
	},
}

// errNotFound mirrors the CLI failing on a missing container.
var errNotFound = errors.New("docker: no such container")

func engineGet(ctx context.Context, path string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker"+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := engine.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxEngineBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxEngineBody {
		return nil, errors.New("docker: response too large")
	}
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return nil, errNotFound
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("docker: HTTP %d", resp.StatusCode)
	}
	return body, nil
}

// engineAnswer serves `docker inspect -f <id|status>` and `docker logs
// --since 2m --tail 400`; ok=false means: run the CLI.
func engineAnswer(ctx context.Context, args []string) ([]byte, bool, error) {
	switch {
	case len(args) == 4 && args[0] == "inspect" && args[1] == "-f" && (args[2] == idTemplate || args[2] == statusTemplate) && containerRE.MatchString(args[3]):
		body, err := engineGet(ctx, "/containers/"+url.PathEscape(args[3])+"/json")
		if errors.Is(err, errNotFound) {
			return []byte("Error: No such object: " + args[3] + "\n"), true, err
		}
		if err != nil {
			return nil, false, nil
		}
		var c struct {
			ID    string `json:"Id"`
			State struct {
				Status string
				Health *struct{ Status string }
			}
		}
		if json.Unmarshal(body, &c) != nil || c.ID == "" || c.State.Status == "" {
			return nil, false, nil
		}
		if args[2] == idTemplate {
			return []byte(c.ID + "\n"), true, nil
		}
		health := ""
		if c.State.Health != nil {
			health = c.State.Health.Status
		}
		return []byte(c.State.Status + " " + health + "\n"), true, nil
	case len(args) == 6 && args[0] == "logs" && args[1] == "--since" && args[3] == "--tail" && containerRE.MatchString(args[5]):
		since, err := time.ParseDuration(args[2])
		tail, terr := strconv.Atoi(args[4])
		if err != nil || terr != nil || since <= 0 || tail <= 0 {
			return nil, false, nil
		}
		q := url.Values{"stdout": {"1"}, "stderr": {"1"}, "since": {strconv.FormatInt(engineNow().Add(-since).Unix(), 10)}, "tail": {strconv.Itoa(tail)}}
		body, err := engineGet(ctx, "/containers/"+url.PathEscape(args[5])+"/logs?"+q.Encode())
		if errors.Is(err, errNotFound) {
			return []byte("Error: No such container: " + args[5] + "\n"), true, err
		}
		if err != nil {
			return nil, false, nil
		}
		return demux(body), true, nil
	}
	return nil, false, nil
}

// demux strips the 8-byte stream headers Docker adds to the logs of a
// container without a TTY; a TTY container's log is already plain.
func demux(b []byte) []byte {
	var out bytes.Buffer
	rest := b
	for len(rest) > 0 {
		if len(rest) < 8 || rest[0] > 2 || rest[1] != 0 || rest[2] != 0 || rest[3] != 0 {
			return b
		}
		n := int(binary.BigEndian.Uint32(rest[4:8]))
		if n > len(rest)-8 {
			return b
		}
		out.Write(rest[8 : 8+n])
		rest = rest[8+n:]
	}
	return out.Bytes()
}
