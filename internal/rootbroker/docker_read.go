package rootbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

// statusEngine answers the status listing the server asks for every few
// seconds (host_triage, health, self-heal: ~23 docker CLI runs a minute in
// a 13.11 trace) from the Engine API socket. The rows carry the fields
// every reader uses — Names, Image, State, Status, with Docker's own
// human Status — in the CLI's order; a socket that does not answer leaves
// the request to the CLI.
var statusEngine = sync.OnceValue(newDockerEngine)

var dockerPS = []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}

func isDockerPS(args []string) bool {
	if len(args) != len(dockerPS) {
		return false
	}
	for i := range args {
		if args[i] != dockerPS[i] {
			return false
		}
	}
	return true
}

func engineStatusRows(ctx context.Context) ([]byte, bool) {
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var list []struct {
		Names                []string
		Image, State, Status string
	}
	if err := statusEngine().json(c, http.MethodGet, "/containers/json?all=1", nil, &list); err != nil {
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

func filterDockerStatus(allowed []string, raw []byte) ([]byte, error) {
	var out bytes.Buffer
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var row struct {
			Names string `json:"Names"`
		}
		if json.Unmarshal(line, &row) != nil || !validContainer(row.Names) {
			return nil, errors.New("Docker status identity unverified: HOLD")
		}
		if contains(allowed, row.Names) {
			out.Write(line)
			out.WriteByte('\n')
		}
	}
	return out.Bytes(), nil
}
