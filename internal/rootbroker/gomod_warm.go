package rootbroker

// MCP-197: a sealed tree test copies Go modules only from root's trusted
// cache and runs offline, so a module absent there broke go2rtc's nested
// `go test` with a misleading "read-only file system". Before such a
// preparation the broker warms the cache in its own short unit: only the
// committed go.mod and go.sum, `go mod download` through the public proxy,
// every new module checked against sum.golang.org; no project file is read
// or run and no VCS is used. The preparation itself stays network-less.

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/heavyqueue"
)

const (
	goModWarmDir = "/run/mcpshka-gomod-warm"
	goModGOPATH  = "/root/.local/share/go" // GOMODCACHE = executor.ModuleCacheRoot
	// The scheduling RPC has 50 s; the warm-up may keep running afterwards
	// and the next preparation finds the modules.
	goModWarmWait = 30 * time.Second
)

var goModWarmCache = executor.ModuleCacheRoot

func goModWarmUnit(repo, commit string) string {
	return "mcpshka-gomod-warm-" + shaHex([]byte(repo + "\x00" + commit))[:24]
}

func committedFile(ctx context.Context, repo, commit, name string) ([]byte, bool) {
	out := &limitedBuffer{limit: 1 << 20}
	if repoGit(ctx, repo, out, "cat-file", "blob", commit+":"+name) != nil || out.truncated {
		return nil, false
	}
	return out.buf.Bytes(), true
}

func goModWarmArgs(unit, dir string) []string {
	env := []string{"HOME=/root", "GOPATH=" + goModGOPATH, "GOMODCACHE=" + goModWarmCache,
		"GOTOOLCHAIN=local", "GOFLAGS=-mod=mod", "GOPROXY=https://proxy.golang.org",
		"GOSUMDB=sum.golang.org", "GONOSUMDB=", "GONOSUMCHECK=", "GOPRIVATE=", "GOINSECURE=",
		"GOVCS=*:off", "GOTELEMETRY=off"}
	args := []string{"--unit=" + unit, "--quiet", "--collect", "--wait",
		"--property=Type=oneshot", "--property=User=root", "--property=Group=root", "--property=UMask=0022",
		"--property=WorkingDirectory=" + dir, "--property=ExecStopPost=/bin/rm -rf " + dir,
		"--property=RuntimeMaxSec=300s", "--property=MemoryMax=512M", "--property=CPUQuota=100%", "--property=TasksMax=64",
		"--property=NoNewPrivileges=yes", "--property=PrivateTmp=yes", "--property=PrivateDevices=yes",
		"--property=ProtectSystem=strict", "--property=ReadWritePaths=" + goModGOPATH + " " + dir,
		"--property=ProtectKernelTunables=yes", "--property=ProtectKernelModules=yes", "--property=ProtectControlGroups=yes",
		"--property=RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6", "--property=RestrictNamespaces=yes",
		"--property=CapabilityBoundingSet=", "--property=StandardOutput=null", "--property=StandardError=journal"}
	for _, e := range env {
		args = append(args, "--setenv="+e)
	}
	return heavyqueue.HeavyUnitArgs(append(args, "--", "/usr/bin/go", "mod", "download"))
}

// warmGoModules fills the trusted cache for the committed module when
// anything is missing. It is best effort: a failure leaves the preparation
// exactly as before (the offline test then fails honestly).
func warmGoModules(ctx context.Context, repo, commit string) string {
	sum, ok := committedFile(ctx, repo, commit, "go.sum")
	if !ok {
		return "" // not a Go module at the root
	}
	missing, err := executor.MissingModules(sum, goModWarmCache)
	if err != nil || len(missing) == 0 {
		return ""
	}
	mod, ok := committedFile(ctx, repo, commit, "go.mod")
	if !ok {
		return ""
	}
	unit := goModWarmUnit(repo, commit)
	dir := filepath.Join(goModWarmDir, unit)
	if os.MkdirAll(goModWarmDir, 0o700) != nil || os.Mkdir(dir, 0o700) != nil {
		return unit + ": already warming" // a previous call owns the directory
	}
	if os.WriteFile(filepath.Join(dir, "go.mod"), mod, 0o600) != nil || os.WriteFile(filepath.Join(dir, "go.sum"), sum, 0o600) != nil {
		_ = os.RemoveAll(dir)
		return ""
	}
	child, cancel := context.WithTimeout(ctx, goModWarmWait)
	defer cancel()
	cmd := exec.CommandContext(child, "/usr/bin/systemd-run", goModWarmArgs(unit, dir)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	err = cmd.Run()
	if child.Err() != nil {
		return unit + ": still running, " + strings.Join(missing[:min(3, len(missing))], " ")
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return unit + ": failed, see journalctl -u " + unit
	}
	return unit + ": warmed " + strings.Join(missing[:min(3, len(missing))], " ")
}
