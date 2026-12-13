package artifacts

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// An owner artifact socket must be handed only to the OS administrator and
// the approved Tailscale Serve route. It deliberately has no TCP alternative.
type ownerIngressPeerKey struct{}

func ownerIngressRootPeer(c net.Conn) bool {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, e := u.SyscallConn()
	if e != nil {
		return false
	}
	var cred *syscall.Ucred
	e = raw.Control(func(fd uintptr) { cred, _ = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED) })
	return e == nil && cred != nil && cred.Uid == 0 && cred.Pid > 0
}
func ownerIngressIdentity(host, audience string) func(*http.Request) (string, bool) {
	return func(r *http.Request) (string, bool) {
		trusted, _ := r.Context().Value(ownerIngressPeerKey{}).(bool)
		// Serve uses localhost for Unix upstreams and overwrites the
		// forwarded host and protocol. Never trust these on another peer.
		hosts := r.Header.Values("X-Forwarded-Host")
		protos := r.Header.Values("X-Forwarded-Proto")
		if !trusted || r.Host != "localhost" || len(hosts) != 1 || !strings.EqualFold(hosts[0], host) ||
			len(protos) != 1 || protos[0] != "https" || len(r.Header.Values("Tailscale-Funnel-Request")) != 0 {
			return "", false
		}
		value := r.Header.Values("Tailscale-User-Login")
		if len(value) != 1 || value[0] != audience {
			return "", false
		}
		return audience, true
	}
}

// NewOwnerArtifactListener prepares an unmounted socket and HTTP server. The
// caller must provide only a provisioned, service-owned private runtime
// directory and an independently audited tailnet-only routing configuration.
// This function does not install any Serve rule or assume that a live route is
// private. The caller owns Shutdown/Close and readiness/error handling.
func NewOwnerArtifactListener(store *PublicationStore, verifier *PublicationVerifier, dir, audience string) (*net.UnixListener, *http.Server, error) {
	if store == nil || verifier == nil || !validPublicationIdentity(audience) || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || dir == "/" {
		return nil, nil, errors.New("artifact socket needs registered store, origin, private directory and owner")
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil || real != dir {
		return nil, nil, errors.New("artifact socket parent is not canonical")
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !info.IsDir() || info.Mode().Perm() != 0700 || !ok || owner.Uid != uint32(os.Geteuid()) {
		return nil, nil, errors.New("artifact socket parent must be service-owned mode 0700")
	}
	path := filepath.Join(dir, "owner-artifacts.sock")
	if _, err = os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		return nil, nil, errors.New("artifact socket path already exists or could not be verified")
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, nil, err
	}
	listener.SetUnlinkOnClose(true)
	if err = os.Chmod(path, 0600); err != nil {
		listener.Close()
		return nil, nil, err
	}
	srv := &http.Server{
		Handler:           store.downloadHandler(ownerIngressIdentity(verifier.origin.Host, audience), "/"),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       20 * time.Second,
		WriteTimeout:      8 * time.Minute,
		MaxHeaderBytes:    16 << 10,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, ownerIngressPeerKey{}, ownerIngressRootPeer(c))
		},
	}
	return listener, srv, nil
}
