package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os/exec"
	"time"

	"mcpshka/internal/artifacts"
)

type ownerServePreflightResult struct {
	State       string `json:"state"`
	Fingerprint string `json:"fingerprint,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

// Only the fixed local-daemon read runs. Never emit raw Serve output; it can
// include the addresses of unrelated private backends.
func ownerServePreflight(ctx context.Context, registeredHost string) ownerServePreflightResult {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/tailscale", "serve", "status", "--json")
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	raw, err := boundedServeOutput(cmd, 65536)
	if err != nil {
		return ownerServePreflightResult{State: "UNKNOWN", Detail: "local Serve snapshot unavailable"}
	}
	if err := artifacts.ValidateOwnerServeBaseline(raw, registeredHost); err != nil {
		return ownerServePreflightResult{State: "HOLD", Detail: err.Error()}
	}
	digest := sha256.Sum256(raw)
	return ownerServePreflightResult{State: "BASELINE_VALID", Fingerprint: hex.EncodeToString(digest[:])}
}

func boundedServeOutput(cmd *exec.Cmd, limit int64) ([]byte, error) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	data, readErr := io.ReadAll(io.LimitReader(out, limit+1))
	if readErr != nil || int64(len(data)) > limit {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if readErr != nil || int64(len(data)) > limit || waitErr != nil {
		return nil, errors.New("owner Serve snapshot absent, incomplete or too large")
	}
	return data, nil
}
