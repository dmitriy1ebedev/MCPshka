package artifacts

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const ownerServeDaemonStatusAPI = "http://local-tailscaled.sock/localapi/v0/status?peers=false"

type ownerServeDaemonStatus struct {
	Version      string
	BackendState string
	Self         *struct {
		DNSName string
		Tags    []string
		UserID  uint64
	}
	User map[uint64]struct {
		LoginName string
	}
}

func (s ownerServeDaemonStatus) verify(c OwnerArtifactProvision, hostname string) error {
	version, _, _ := strings.Cut(strings.TrimSpace(s.Version), "-")
	self := s.Self
	if version != c.TailscaleVersion || s.BackendState != "Running" || self == nil ||
		len(self.Tags) != 0 || self.UserID == 0 || !strings.EqualFold(strings.TrimSuffix(self.DNSName, "."), hostname) ||
		s.User[self.UserID].LoginName != c.Audience {
		return errors.New("registered owner or running Tailscale identity could not be verified")
	}
	return nil
}

func (c ownerServeCAS) daemonStatus(ctx context.Context) (ownerServeDaemonStatus, error) {
	var status ownerServeDaemonStatus
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ownerServeDaemonStatusAPI, nil)
	if err != nil {
		return status, err
	}
	req.Header.Set("Sec-Tailscale", "localapi")
	res, err := c.http.Do(req)
	if err != nil {
		return status, errors.New("local Tailscale status unavailable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return status, errors.New("local Tailscale status unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxServeSnapshot+1))
	if err != nil || len(raw) > maxServeSnapshot || json.Unmarshal(raw, &status) != nil {
		return status, errors.New("local Tailscale status could not be verified")
	}
	return status, nil
}

func checkOwnerServeSocket() error {
	account, err := user.Lookup("mcpshka")
	if err != nil {
		return errors.New("MCPshka service account not found")
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil || uid == 0 {
		return errors.New("MCPshka service account is not unprivileged")
	}
	dir := ownerArtifactRun
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return errors.New("owner Serve runtime directory is not canonical")
	}
	for i, path := range []string{dir, filepath.Join(dir, "owner-artifacts.sock")} {
		st, err := os.Lstat(path)
		if err != nil {
			return errors.New("MCPshka private runtime socket is not ready")
		}
		unix, ok := st.Sys().(*syscall.Stat_t)
		if !ok || uint64(unix.Uid) != uid {
			return errors.New("MCPshka private runtime ownership not verified")
		}
		if i == 0 && (!st.IsDir() || st.Mode().Perm() != 0700) ||
			i == 1 && (st.Mode()&os.ModeSocket == 0 || st.Mode().Perm() != 0600) {
			return errors.New("MCPshka private runtime permissions not verified")
		}
	}
	return nil
}

// ApplyOwnerServeBootstrap is invoked only by a root operator or an exact,
// digest-pinned approved task. For the first mount it refuses a manifest that
// already admits real files. This is not an ACL proof or a publication:
// independent positive and negative HTTPS checks are still required.
func ApplyOwnerServeBootstrap(ctx context.Context, manifestSHA, baselineSHA string) (string, error) {
	if os.Geteuid() != 0 || !validOwnerServePin(manifestSHA) || !validOwnerServePin(baselineSHA) {
		return "HOLD", errors.New("owner Serve bootstrap requires administrative approval and two exact pins")
	}
	c, enabled, err := loadOwnerArtifactProvisionPinned(manifestSHA)
	if err != nil || !enabled || len(c.ApprovedImports) != 0 {
		return "HOLD", errors.New("owner artifact bootstrap requires its exact root manifest without file grants")
	}
	if err := checkOwnerServeSocket(); err != nil {
		return "HOLD", err
	}
	origin, err := url.Parse(c.Origin)
	if err != nil || origin.Port() != "8448" {
		return "HOLD", errors.New("owner Serve origin does not match the bootstrap listener")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := newOwnerServeCAS()
	status, err := client.daemonStatus(ctx)
	if err != nil {
		return "HOLD", err
	}
	if err := status.verify(c, origin.Hostname()); err != nil {
		return "HOLD", err
	}
	return client.apply(ctx, origin.Host, baselineSHA, func(raw []byte) error {
		return persistOwnerServeBaseline(baselineSHA, raw)
	})
}

func validOwnerServePin(digest string) bool {
	raw, err := hex.DecodeString(digest)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == digest
}

func ownerServeBaselinePath(digest string) string {
	return filepath.Join(filepath.Dir(OwnerArtifactProvisionPath), "owner-serve-baseline-"+digest+".json")
}

// persistOwnerServeBaseline writes the rollback evidence and a durable
// reservation before the first POST. An existing reservation requires
// observation or explicit rollback; it is never overwritten or retried.
func persistOwnerServeBaseline(digest string, raw []byte) error {
	path := ownerServeBaselinePath(digest)
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := os.CreateTemp(dir.Name(), ".owner-serve-baseline-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.Write(raw)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := os.Link(f.Name(), path); err != nil {
		return errors.New("owner Serve baseline could not be reserved; inspect any existing receipt before retrying")
	}
	return dir.Sync()
}

// RollbackOwnerServeBootstrap removes the fixed mount only while the whole
// live snapshot still matches the approved delta. The backend need not be up.
func RollbackOwnerServeBootstrap(ctx context.Context, manifestSHA, baselineSHA string) (string, error) {
	if os.Geteuid() != 0 || !validOwnerServePin(manifestSHA) || !validOwnerServePin(baselineSHA) {
		return "HOLD", errors.New("owner Serve rollback requires administrative approval and two exact pins")
	}
	c, enabled, err := loadOwnerArtifactProvisionPinned(manifestSHA)
	if err != nil || !enabled {
		return "HOLD", errors.New("owner Serve rollback requires the exact root manifest")
	}
	origin, err := url.Parse(c.Origin)
	if err != nil || origin.Port() != "8448" {
		return "HOLD", errors.New("owner Serve origin does not match the bootstrap listener")
	}
	f, err := os.OpenFile(ownerServeBaselinePath(baselineSHA), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "HOLD", errors.New("owner Serve rollback baseline receipt unavailable")
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > maxServeSnapshot {
		return "HOLD", errors.New("owner Serve rollback baseline receipt not protected")
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return "HOLD", errors.New("owner Serve rollback baseline receipt must be root-owned")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxServeSnapshot+1))
	if err != nil || len(raw) > maxServeSnapshot || serveSnapshotSHA(raw) != baselineSHA {
		return "HOLD", errors.New("owner Serve rollback baseline digest mismatch")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := newOwnerServeCAS()
	status, err := client.daemonStatus(ctx)
	if err != nil {
		return "HOLD", err
	}
	if err := status.verify(c, origin.Hostname()); err != nil {
		return "HOLD", err
	}
	return client.rollback(ctx, origin.Host, raw)
}

// ReadOwnerServeBootstrapBaseline uses the same daemon bytes and revision
// checks as apply so the pinned hashes are independent of CLI formatting.
func ReadOwnerServeBootstrapBaseline(ctx context.Context, host string) (string, error) {
	raw, _, err := newOwnerServeCAS().fetch(ctx)
	if err != nil {
		return "", err
	}
	if err = ValidateOwnerServeBaseline(raw, host); err != nil {
		return "", err
	}
	return serveSnapshotSHA(raw), nil
}
