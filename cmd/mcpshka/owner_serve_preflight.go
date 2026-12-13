package main

import (
	"context"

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
	fingerprint, err := artifacts.ReadOwnerServeBootstrapBaseline(ctx, registeredHost)
	if err != nil {
		return ownerServePreflightResult{State: "HOLD", Detail: err.Error()}
	}
	return ownerServePreflightResult{State: "BASELINE_VALID", Fingerprint: fingerprint}
}
