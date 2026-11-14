package rootbroker

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpshka/internal/diagprovider"
	"mcpshka/internal/heavyqueue"
)

// diag-release SESSION OWNER COMMIT VERSION installs a DIAG build under the
// owner's Face ID window (until now DIAG was copied to /usr/local/bin by
// hand). The root worker takes the commit only if DIAG's main contains it,
// extracts it with git archive (regular files only), builds offline, smokes
// the new binary as nobody, swaps diag and diagd keeping .previous, restarts
// diagd and rolls back if the installed pair does not answer. The result is
// public JSON in diagReleaseResults; diag_release_status reads it.

var (
	diagReleaseRepo    = "/root/repos/diag"
	diagReleaseBin     = "/usr/local/bin"
	diagReleaseResults = "/var/lib/mcpshka-diag-release"
	diagReleaseGo      = "/usr/lib/go-1.27/bin/go"
	diagVersion        = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,6}(-[0-9A-Za-z.]{1,32})?$`)
	diagVersionDecl    = regexp.MustCompile(`(?m)^\s*Version\s*=\s*"([^"]+)"`)
)

const diagModule = "gitverse.ru/dmitriy_1ebedev/diag/internal/version"

func validateDiagInstall(args []string) error {
	if len(args) != 5 || args[0] != "diag-release" || !validHex(args[1], 32) || !safeOwner(args[2]) || args[2] == "local-stdio" ||
		!validHex(args[3], 40) || !diagVersion.MatchString(args[4]) {
		return errors.New("diag-release requires session, owner, 40-hex commit and version")
	}
	return nil
}

// DiagReleaseUnit names the worker unit of one version.
func DiagReleaseUnit(version string) string {
	return "mcpshka-diag-release-" + strings.NewReplacer(".", "", "-", "").Replace(version)
}

func runDiagRelease(ctx context.Context, args []string) ([]byte, error) {
	if err := validateDiagInstall(args); err != nil {
		return nil, err
	}
	if err := validateRootOwnedExecutable("/usr/local/libexec/mcpshka-broker"); err != nil {
		return nil, err
	}
	lock, _, err := adminLegacyLeaseSession(args, time.Now())
	if err != nil {
		return nil, err
	}
	lock.Close()
	unit := DiagReleaseUnit(args[4])
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", diagReleaseUnitArgs(unit, args[3], args[4])...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("diag release not started (unit %s): %.1024s", unit, bytes.TrimSpace(out))
	}
	return json.Marshal(DiagReleaseResult{Version: args[4], Commit: args[3], Unit: unit, State: "STARTED"})
}

// diagReleaseUnitArgs: the build yields the CPU to the gateway's network
// services (CPUWeight 20 like every other heavy unit; 14.11.2026 a DIAG build
// beside agent tests drove load to 14 and the home internet stalled) and waits
// its turn in the host heavy queue inside the worker.
func diagReleaseUnitArgs(unit, commit, version string) []string {
	return []string{"--unit=" + unit, "--collect", "--no-block", "--quiet",
		"--property=Type=oneshot", "--property=User=root", "--property=Group=root", "--property=UMask=0022",
		"--property=RuntimeMaxSec=1800s", "--property=MemoryMax=1G", "--property=CPUQuota=200%", "--property=TasksMax=64",
		"--property=Nice=10", "--property=IOSchedulingClass=idle", "--property=CPUWeight=20", "--property=IOWeight=10",
		"--property=RestrictAddressFamilies=AF_UNIX",
		"/usr/local/libexec/mcpshka-broker", "diag-release-worker", commit, version}
}

// diagReleaseQueueLimit bounds the wait for the heavy queue; the build itself
// keeps its own 840 s budget after admission.
const diagReleaseQueueLimit = 15 * time.Minute

// DiagReleaseResult is the worker's public report.
type DiagReleaseResult struct {
	Version  string    `json:"version"`
	Commit   string    `json:"commit"`
	Unit     string    `json:"unit"`
	State    string    `json:"state"` // STARTED, INSTALLED, ROLLED_BACK, FAILED
	Previous string    `json:"previous_version,omitempty"`
	Diag     string    `json:"diag_sha256,omitempty"`
	Diagd    string    `json:"diagd_sha256,omitempty"`
	Error    string    `json:"error,omitempty"`
	Finished time.Time `json:"finished_at"`
}

// RunDiagReleaseWorker runs as root in its own unit and always leaves a
// result file, also when it refuses.
func RunDiagReleaseWorker(args []string) ([]byte, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("diag release worker must run as root")
	}
	if len(args) != 2 || !validHex(args[0], 40) || !diagVersion.MatchString(args[1]) {
		return nil, errors.New("diag release worker arguments")
	}
	res := DiagReleaseResult{Commit: args[0], Version: args[1], Unit: DiagReleaseUnit(args[1])}
	err := diagReleaseQueued(func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 840*time.Second)
		defer cancel()
		return diagRelease(ctx, &res)
	})
	if err != nil {
		res.Error = err.Error()
		if res.State == "" {
			res.State = "FAILED"
		}
	}
	res.Finished = time.Now().UTC()
	raw, _ := json.Marshal(res)
	if e := os.MkdirAll(diagReleaseResults, 0o755); e == nil {
		_ = writeRootFile(filepath.Join(diagReleaseResults, res.Version+".json"), raw, 0o644)
	}
	return raw, err
}

// diagReleaseQueued runs build after the host heavy queue admits it, so it
// never overlaps agent tests or another release on H96.
var diagReleaseQueued = func(build func() error) error {
	ticket, err := heavyqueue.Host().Enqueue("diag-release")
	if err != nil {
		return fmt.Errorf("heavy queue: %w", err)
	}
	defer ticket.Close()
	wait, cancel := context.WithTimeout(context.Background(), diagReleaseQueueLimit)
	err = ticket.Wait(wait, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("heavy queue: %w", err)
	}
	return build()
}

func diagRelease(ctx context.Context, res *DiagReleaseResult) error {
	git := func(a ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"-c", "safe.directory=" + diagReleaseRepo, "-C", diagReleaseRepo}, a...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "HOME=/nonexistent"}
		return cmd.Output()
	}
	if _, err := git("merge-base", "--is-ancestor", res.Commit, "refs/heads/main"); err != nil {
		return errors.New("commit is not on DIAG main: HOLD")
	}
	date, err := git("log", "-1", "--format=%cI", res.Commit)
	if err != nil {
		return err
	}
	archive, err := git("archive", "--format=tar", res.Commit)
	if err != nil {
		return errors.New("git archive failed")
	}
	work, err := os.MkdirTemp("", "mcpshka-diag-release-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	src := filepath.Join(work, "src")
	if err := extractRegular(archive, src); err != nil {
		return err
	}
	decl, err := os.ReadFile(filepath.Join(src, "internal/version/version.go"))
	if m := diagVersionDecl.FindSubmatch(decl); err != nil || m == nil || string(m[1]) != res.Version {
		return fmt.Errorf("commit %s does not declare DIAG version %s: HOLD", res.Commit[:12], res.Version)
	}
	ldflags := fmt.Sprintf("-s -w -X %s.Version=%s -X %s.Commit=%s -X %s.Date=%s", diagModule, res.Version, diagModule, res.Commit[:12], diagModule, strings.TrimSpace(string(date)))
	built := map[string]string{"diag": filepath.Join(work, "diag"), "diagd": filepath.Join(work, "diagd")}
	for name, out := range built {
		cmd := exec.CommandContext(ctx, diagReleaseGo, "build", "-trimpath", "-buildvcs=false", "-ldflags", ldflags, "-o", out, "./cmd/"+name)
		cmd.Dir = src
		cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + work, "GOCACHE=" + filepath.Join(work, "cache"), "GOPATH=" + filepath.Join(work, "gopath"),
			"GOPROXY=off", "GOFLAGS=-mod=readonly", "GOTOOLCHAIN=local", "CGO_ENABLED=0", "GOTELEMETRY=off"}
		if raw, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("build %s failed: %.1024s", name, bytes.TrimSpace(raw))
		}
	}
	if err := os.Chmod(work, 0o755); err != nil {
		return err
	}
	if err := diagAnswers(ctx, built["diag"], res.Version, true); err != nil {
		return fmt.Errorf("new DIAG smoke: %w", err)
	}
	res.Previous = installedDiagVersion(ctx)
	if err := swapDiag(built); err != nil {
		return err
	}
	res.Diag, res.Diagd = fileSHA(filepath.Join(diagReleaseBin, "diag")), fileSHA(filepath.Join(diagReleaseBin, "diagd"))
	if err := restartDiagd(ctx); err == nil {
		if err = diagAnswers(ctx, filepath.Join(diagReleaseBin, "diag"), res.Version, false); err == nil {
			res.State = "INSTALLED"
			return nil
		}
	}
	for _, name := range []string{"diag", "diagd"} {
		prev := filepath.Join(diagReleaseBin, name+".previous")
		if raw, e := os.ReadFile(prev); e == nil {
			_ = writeRootFile(filepath.Join(diagReleaseBin, name), raw, 0o755)
		}
	}
	_ = restartDiagd(ctx)
	res.State = "ROLLED_BACK"
	return errors.New("installed DIAG did not answer; previous diag and diagd restored")
}

// extractRegular unpacks only directories and regular files inside dir: a
// symlink in the tree could make the build read root's files.
func extractRegular(archive []byte, dir string) error {
	r := tar.NewReader(bytes.NewReader(archive))
	var total int64
	for {
		h, err := r.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(h.Name)
		if name == "pax_global_header" || h.Typeflag == tar.TypeXGlobalHeader {
			continue
		}
		if filepath.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return errors.New("archive path escapes: HOLD")
		}
		path := filepath.Join(dir, name)
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if total += h.Size; total > 512<<20 {
				return errors.New("DIAG tree too large: HOLD")
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, io.LimitReader(r, h.Size))
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("DIAG tree has a non-regular entry %s: HOLD", name)
		}
	}
}

// diagAnswers checks version and the capabilities schema MCPshka parses;
// the not yet installed build runs as nobody.
func diagAnswers(ctx context.Context, bin, version string, unprivileged bool) error {
	run := func(a ...string) ([]byte, error) {
		c, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		argv := append([]string{bin}, a...)
		if unprivileged {
			argv = append([]string{"/usr/bin/setpriv", "--reuid=nobody", "--regid=nogroup", "--clear-groups", "--no-new-privs"}, argv...)
		}
		cmd := exec.CommandContext(c, argv[0], argv[1:]...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "HOME=/nonexistent"}
		cmd.Dir = "/"
		return cmd.Output()
	}
	raw, err := run("version")
	if f := strings.Fields(string(raw)); err != nil || len(f) < 2 || f[0] != "diag" || f[1] != version {
		return fmt.Errorf("version is not %s", version)
	}
	raw, err = run("capabilities", "--json")
	if err != nil {
		return errors.New("capabilities failed")
	}
	_, err = diagprovider.ParseDIAGCapabilities(raw)
	return err
}

func installedDiagVersion(ctx context.Context) string {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(c, filepath.Join(diagReleaseBin, "diag"), "version").Output()
	if f := strings.Fields(string(raw)); err == nil && len(f) >= 2 {
		return f[1]
	}
	return ""
}

func swapDiag(built map[string]string) error {
	for _, name := range []string{"diag", "diagd"} {
		raw, err := os.ReadFile(built[name])
		if err != nil {
			return err
		}
		dst := filepath.Join(diagReleaseBin, name)
		if cur, err := os.ReadFile(dst); err == nil {
			if err := writeRootFile(dst+".previous", cur, 0o755); err != nil {
				return err
			}
		}
		if err := writeRootFile(dst, raw, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func restartDiagd(ctx context.Context) error {
	c, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if err := exec.CommandContext(c, "/usr/bin/systemctl", "restart", "diagd.service").Run(); err != nil {
		return err
	}
	for i := 0; i < 20; i++ {
		if exec.CommandContext(c, "/usr/bin/systemctl", "is-active", "--quiet", "diagd.service").Run() == nil {
			return nil
		}
		time.Sleep(time.Second)
	}
	return errors.New("diagd not active")
}

func fileSHA(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return hexSHA(raw)
}
