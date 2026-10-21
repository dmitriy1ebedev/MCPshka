package protectedcore

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func brokerRepoRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller failed")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
}

func TestBrokerPackagingAllowsOnlyBoundedTrafficCapture(t *testing.T) {
	root := brokerRepoRoot(t)
	unit, err := os.ReadFile(filepath.Join(root, "packaging", "systemd", "mcpshka-broker.service"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(unit)
	for _, want := range []string{
		"ProtectSystem=strict",
		"ReadWritePaths=/var/lib/diag/traffic-runs",
		"RestrictAddressFamilies=AF_UNIX AF_NETLINK AF_PACKET",
		"CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW",
		"AmbientCapabilities=CAP_NET_ADMIN CAP_NET_RAW",
		"NoNewPrivileges=true",
		// Only the protected integration store is exposed from /root, read-only.
		"ProtectHome=tmpfs",
		"BindReadOnlyPaths=-/root/repos/mcpshka-controlled\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("broker unit missing %q", want)
		}
	}
	for _, forbidden := range []string{"AF_INET ", "AF_INET6", "CAP_SYS_ADMIN", "ReadWritePaths=/ ", "ProtectHome=true", "ProtectHome=read-only", "BindPaths=", "ReadWritePaths=/root"} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("broker unit unexpectedly contains %q", forbidden)
		}
	}

	installer, err := os.ReadFile(filepath.Join(root, "packaging", "native", "install-broker.sh"))
	if err != nil {
		t.Fatal(err)
	}
	installText := string(installer)
	for _, want := range []string{
		"DIAG_TRAFFIC_SOURCE=\"$ROOT_DIR/packaging/native/diag-traffic-route-observe.py\"",
		"DIAG_TRAFFIC_TARGET=\"/usr/local/libexec/diag-traffic-route-observe\"",
		"DIAG_TRAFFIC_SHA256=\"6c60580612e0236e2b8f7afcfd6980771e62597606ed192fa57b54a450cde5e1\"",
		"TRAFFIC_RUNS_ROOT=\"/var/lib/diag/traffic-runs\"",
		"install -d -o root -g mcpshka -m 2770 \"$TRAFFIC_RUNS_ROOT\"",
	} {
		if !strings.Contains(installText, want) {
			t.Fatalf("broker installer missing %q", want)
		}
	}

	helper := filepath.Join(root, "packaging", "native", "diag-traffic-route-observe.py")
	info, err := os.Stat(helper)
	if err != nil {
		t.Fatal(err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		t.Fatalf("invalid bundled DIAG helper: mode=%v size=%d", info.Mode(), info.Size())
	}
}
