package artifacts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const ownerServeAPI = "http://local-tailscaled.sock/localapi/v0/serve-config"
const ownerServeLocalSocket = "/var/run/tailscale/tailscaled.sock"
const maxServeSnapshot = 65536

// ownerServeCAS has no general LocalAPI method. The eventual approved root
// recipe can use only the fixed transactional Serve-config endpoint.
type ownerServeCAS struct {
	http *http.Client
}

func newOwnerServeCAS() ownerServeCAS {
	dial := &net.Dialer{Timeout: 2 * time.Second}
	return ownerServeCAS{http: &http.Client{
		Timeout: 5 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return dial.DialContext(ctx, "unix", ownerServeLocalSocket)
			},
		},
	}}
}

func (c ownerServeCAS) fetch(ctx context.Context) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ownerServeAPI, nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Sec-Tailscale", "localapi")
	res, err := c.http.Do(req)
	if err != nil {
		return nil, "", errors.New("owner Serve snapshot unavailable")
	}
	defer res.Body.Close()
	etag := res.Header.Get("ETag")
	if res.StatusCode != http.StatusOK || !validServeETag(etag) {
		return nil, "", errors.New("owner Serve snapshot lacks a strong daemon revision")
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, maxServeSnapshot+1))
	if err != nil || len(b) == 0 || len(b) > maxServeSnapshot {
		return nil, "", errors.New("owner Serve snapshot is incomplete or too large")
	}
	return b, etag, nil
}

func validServeETag(tag string) bool {
	return tag != "" && len(tag) <= 128 && !strings.ContainsAny(tag, "*, \t\r\n") &&
		!strings.HasPrefix(tag, "W/")
}

func serveSnapshotSHA(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// apply performs at most one conditional write. The parent recipe must first
// independently validate the owner/ACL, backend socket, manifest and Face ID,
// then supply the exact approved baseline hash. No uncertain write is replayed.
func (c ownerServeCAS) apply(ctx context.Context, host, baselineSHA string, saveBaseline func([]byte) error) (string, error) {
	before, etag, err := c.fetch(ctx)
	if err != nil {
		return "HOLD", err
	}
	if serveSnapshotSHA(before) != baselineSHA {
		return "HOLD", errors.New("owner Serve baseline changed after approval")
	}
	after, err := PlanOwnerServeRoute(before, host)
	if err != nil {
		return "HOLD", err
	}
	if err := saveBaseline(before); err != nil {
		return "HOLD", err
	}
	return c.write(ctx, etag, after, func(live []byte) error {
		return VerifyOwnerServeRouteDelta(before, live, host)
	})
}

func (c ownerServeCAS) rollback(ctx context.Context, host string, before []byte) (string, error) {
	live, etag, err := c.fetch(ctx)
	if err != nil {
		return "HOLD", err
	}
	if bytes.Equal(before, live) {
		return "OBSERVED", nil
	}
	restored, err := PlanOwnerServeRollback(before, live, host)
	if err != nil {
		return "HOLD", err
	}
	return c.write(ctx, etag, restored, func(current []byte) error {
		return VerifyOwnerServeRouteDelta(current, live, host)
	})
}

func (c ownerServeCAS) write(ctx context.Context, etag string, after []byte, verify func([]byte) error) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, ownerServeAPI, bytes.NewReader(after))
	if err != nil {
		return "HOLD", err
	}
	req.Header.Set("If-Match", etag)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Tailscale", "localapi")
	// Set GetBody to nil as well: there is no authorized write replay.
	req.GetBody = nil
	res, writeErr := c.http.Do(req)
	if res != nil {
		res.Body.Close()
		if res.StatusCode == http.StatusPreconditionFailed {
			return "HOLD", errors.New("owner Serve revision changed during conditional write; no write")
		}
	}
	live, _, err := c.fetch(ctx)
	if err != nil || verify(live) != nil {
		return "UNKNOWN", errors.New("owner Serve write outcome not verified; do not retry")
	}
	if writeErr != nil || res == nil || res.StatusCode != http.StatusOK {
		return "OBSERVED", nil
	}
	return "APPLIED", nil
}
