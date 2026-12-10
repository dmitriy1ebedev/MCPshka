package releaseapplystatus

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// InstalledVersion is the running MCPshka version from /healthz ("" when unknown).
func InstalledVersion(ctx context.Context) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:8765/healthz", nil)
	if err != nil {
		return ""
	}
	res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	var h struct {
		Version string `json:"version"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&h) != nil {
		return ""
	}
	return h.Version
}
