package rootbroker

import (
	"strings"
	"testing"
)

// The warm-up may reach only the checksum-verified proxy: no VCS, no
// direct fallback, no foreign toolchain, root cache as the only target.
func TestGoModWarmArgsStayInsideTheTrustedPath(t *testing.T) {
	args := strings.Join(goModWarmArgs("mcpshka-gomod-warm-x", "/run/mcpshka-gomod-warm/x"), "\n")
	for _, want := range []string{"--setenv=GOPROXY=https://proxy.golang.org\n", "--setenv=GOSUMDB=sum.golang.org", "--setenv=GOVCS=*:off",
		"--setenv=GOTOOLCHAIN=local", "--setenv=GONOSUMDB=\n", "--setenv=GOMODCACHE=/root/.local/share/go/pkg/mod",
		"--property=ProtectSystem=strict", "--property=ReadWritePaths=/root/.local/share/go /run/mcpshka-gomod-warm/x",
		"--property=CapabilityBoundingSet=\n", "--property=RuntimeMaxSec=300s", "--\n/usr/bin/go\nmod\ndownload"} {
		if !strings.Contains(args+"\n", want) {
			t.Fatalf("missing %q in\n%s", want, args)
		}
	}
	if strings.Contains(args, "direct") || strings.Contains(args, "GOFLAGS=-mod=vendor") {
		t.Fatal("direct VCS fallback allowed")
	}
}

func TestGoModWarmUnitIsStablePerCommit(t *testing.T) {
	a, b := goModWarmUnit("/root/repos/go2rtc", "aa"), goModWarmUnit("/root/repos/go2rtc", "bb")
	if a == b || a != goModWarmUnit("/root/repos/go2rtc", "aa") || !strings.HasPrefix(a, "mcpshka-gomod-warm-") {
		t.Fatal(a, b)
	}
}
