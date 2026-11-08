package rootbroker

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/systemdsvc"
)

const (
	DefaultConfigPath   = "/etc/mcpshka/broker.json"
	diagTrafficHelper   = "/usr/local/libexec/diag-traffic-route-observe"
	diagTrafficRunsRoot = "/var/lib/diag/traffic-runs"
	maxOutputBytes      = 64 * 1024
	commandTimeout      = 30 * time.Second
)

type Config struct {
	SystemdStatus   []string `json:"systemd_status"`
	SystemdRestart  []string `json:"systemd_restart"`
	SystemdMutation []string `json:"systemd_mutation"`
	DockerRead      []string `json:"docker_read"`
	DockerRestart   []string `json:"docker_restart"`
	DockerMutation  []string `json:"docker_mutation"`
	DockerTerminal  []string `json:"docker_terminal"`
}

func LoadConfig(path string) (Config, error) {
	if path == "" {
		path = DefaultConfigPath
	}
	info, err := os.Lstat(path)
	if err != nil {
		return Config{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return Config{}, errors.New("broker config must be a regular non-symlink file")
	}
	if info.Mode().Perm()&0077 != 0 {
		return Config{}, fmt.Errorf("broker config permissions too broad: %o", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, err
	}
	systemdNames := append(append(append([]string{}, cfg.SystemdStatus...), cfg.SystemdRestart...), cfg.SystemdMutation...)
	for _, name := range systemdNames {
		if !validUnit(name) {
			return Config{}, fmt.Errorf("invalid systemd unit %q", name)
		}
	}
	dockerNames := append(append(append([]string{}, cfg.DockerRead...), cfg.DockerRestart...), cfg.DockerMutation...)
	dockerNames = append(dockerNames, cfg.DockerTerminal...)
	for _, name := range dockerNames {
		if !validContainer(name) {
			return Config{}, fmt.Errorf("invalid docker container %q", name)
		}
	}
	return cfg, nil
}

func Run(ctx context.Context, cfg Config, family string, args []string) ([]byte, error) {
	if family == "docker" && len(args) > 0 && args[0] == "logs-page" {
		return runDockerLogsPage(ctx, cfg, args)
	}

	if family == "storage" {
		return runStorage(ctx, args)
	}
	if family == "health" {
		return runHealth(ctx, args)
	}
	if family == "release-proof" {
		return runReleaseProof(ctx, args)
	}
	if family == "historical-fence" {
		return runHistoricalFenceProof(ctx, args)
	}
	if family == "admin-session" {
		return RunAdminSession(ctx, args)
	}
	if family == "root-task" {
		return RunRootTask(ctx, args)
	}
	if family == "passkey" {
		return RunPasskey(ctx, args)
	}
	if family == "docker-terminal" {
		return runDockerTerminal(ctx, cfg, args)
	}
	if family == "executor" {
		return runExecutor(ctx, args)
	}
	if family == "rootledger-reap" {
		return runRootLedgerReap(ctx, args)
	}
	if family == "wifi-scan" {
		return runWifiScan(ctx, args)
	}
	if family == "diag-observer" {
		return runDiagObserver(ctx, args)
	}
	if family == "docker-smoke" {
		return runDockerSmoke(ctx, args)
	}
	if family == "ha-config" {
		return runHAConfig(args)
	}
	if family == "approved-task" {
		return runApprovedTask(ctx, args)
	}
	if family == "agent-login" {
		return runAgentLogin(ctx, args)
	}
	if family == "executor-self-heal" {
		return runExecutorSelfHeal(ctx, args)
	}
	var bin string
	switch family {
	case "systemctl":
		if err := validateSystemctl(cfg, args); err != nil {
			return nil, err
		}
		bin = "/usr/bin/systemctl"
	case "journalctl":
		if err := validateJournalctl(cfg, args); err != nil {
			return nil, err
		}
		bin = "/usr/bin/journalctl"
	case "docker":
		if err := validateDocker(cfg, args); err != nil {
			return nil, err
		}
		bin = "/usr/bin/docker"
	case "systemd-run":
		if err := validateSystemdRun(args); err != nil {
			return nil, err
		}
		bin = "/usr/bin/systemd-run"
	case "codex":
		if err := validateCodexBridge(args); err != nil {
			return nil, err
		}
		if args[0] == "task_submit" {
			// Serialize native task admission with owner-bound session load/resume.
			lock, err := openMutationLock(filepath.Join(taskRoot, "codex-admission.lock"))
			if err != nil {
				return nil, err
			}
			defer lock.Close()
		}
		bin = codexBridgePath()
		if err := validateRootOwnedExecutable(bin); err != nil {
			return nil, err
		}
	case "release-probe":
		if err := validateReleaseProbe(args); err != nil {
			return nil, err
		}
		bin = "/usr/local/libexec/mcpshka-release-probe.py"
		if err := validateRootOwnedExecutable(bin); err != nil {
			return nil, err
		}
	case "rescue":
		if err := validateRescue(args); err != nil {
			return nil, err
		}
		bin = "/usr/local/libexec/mcpshka-rescue.py"
		if err := validateRootOwnedExecutable(bin); err != nil {
			return nil, err
		}
	case "state-backup":
		if err := validateStateBackup(args); err != nil {
			return nil, err
		}
		bin = "/usr/local/libexec/mcpshka-state-backup.py"
		if err := validateRootOwnedExecutable(bin); err != nil {
			return nil, err
		}
	case "diag-traffic":
		if err := validateDiagTraffic(args); err != nil {
			return nil, err
		}
		if err := validateRootOwnedExecutable(diagTrafficHelper); err != nil {
			return nil, fmt.Errorf("diag traffic helper: %w", err)
		}
		bin = diagTrafficHelper
	case "diag-smoke":
		if err := validateDiagSmoke(args); err != nil {
			return nil, err
		}
		if err := validateRootOwnedExecutable(diagSmokeHelper); err != nil {
			return nil, fmt.Errorf("diag smoke helper not installed: %w", err)
		}
		bin = diagSmokeHelper
	case "diag-release":
		if err := validateDiagRelease(args); err != nil {
			return nil, err
		}
		if err := validateRootOwnedExecutable(diagReleaseHelper); err != nil {
			return nil, fmt.Errorf("diag release helper not installed: %w", err)
		}
		bin = diagReleaseHelper
	default:
		return nil, fmt.Errorf("unsupported broker family %q", family)
	}
	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	cmd := exec.CommandContext(child, bin, args...)
	if family == "codex" || family == "state-backup" || family == "rescue" || family == "release-probe" {
		// Keep the broker's ProtectHome/PrivateTmp/read-only filesystem intact.
		// Only pinned short-lived capability clients run in bounded transient units.
		digest := sha256.Sum256([]byte(family + "\x00" + strings.Join(args, "\x00")))
		unit := fmt.Sprintf("mcpshka-cap-%x", digest[:12])
		if family == "release-probe" {
			// A retry after a client timeout collided with the still running
			// probe of the same arguments (BUG-20261023-68).
			nonce := make([]byte, 4)
			_, _ = rand.Read(nonce)
			unit += fmt.Sprintf("-%x", nonce)
		}
		argv := []string{"--quiet", "--collect", "--wait", "--pipe", "--unit=" + unit, "--property=Type=exec", "--property=RuntimeMaxSec=30s", "--property=TimeoutStartSec=30s", "--property=MemoryMax=256M", "--property=CPUQuota=50%", "--property=TasksMax=32", "--property=UMask=0077", "--property=NoNewPrivileges=yes", "/usr/bin/python3", bin, args[0]}
		if family == "rescue" {
			argv = append(argv, args[1:]...)
		}
		if family == "state-backup" {
			argv = append(argv, args[1])
		}
		if family == "release-probe" {
			argv = append(argv[:len(argv)-3], "--property=CapabilityBoundingSet=CAP_DAC_READ_SEARCH", "--property=ProtectSystem=strict", "--property=ProtectHome=read-only", "--property=ReadWritePaths=/usr/local/bin", "/usr/bin/python3", "-I", "-S", bin, args[0], args[1])
		}
		cmd = exec.CommandContext(child, "/usr/bin/systemd-run", argv...)
		if family == "codex" {
			cmd.Stdin = strings.NewReader(args[1])
		}
	}
	if family == "diag-smoke" || family == "diag-release" {
		// Only a root-owned, pinned helper may SCHEDULE a durable DIAG job.
		// No arbitrary executable, flags, Docker socket, shell or OAuth path
		// can be supplied by an MCP client. The helper must return quickly.
		cmd = exec.CommandContext(child, "/usr/bin/systemd-run", diagBoundedExecArgs(family, bin, args)...)
	}
	cmd.Env = []string{
		"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
		"LANG=C.UTF-8", "LC_ALL=C.UTF-8", "HOME=/nonexistent",
	}
	var out limitedBuffer
	out.limit = maxOutputBytes
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if family == "docker" && args[0] == "ps" {
		if child.Err() != nil {
			return nil, child.Err()
		}
		if out.truncated {
			return nil, errors.New("broker output exceeded limit")
		}
		if err != nil {
			return nil, err
		}
		return filterDockerStatus(cfg.DockerRead, out.Bytes())
	}
	if child.Err() != nil {
		return out.Bytes(), child.Err()
	}
	if out.truncated {
		return out.Bytes(), errors.New("broker output exceeded limit")
	}
	return out.Bytes(), err
}

func validateSystemctl(cfg Config, args []string) error {
	if len(args) == 0 {
		return errors.New("missing systemctl operation")
	}
	switch args[0] {
	case "start", "stop", "restart":
		if len(args) != 2 || !validUnit(args[1]) {
			return errors.New("systemd mutation not allowlisted")
		}
		allowed := contains(cfg.SystemdMutation, args[1]) || (args[0] == "restart" && contains(cfg.SystemdRestart, args[1]))
		if !allowed {
			return errors.New("systemd mutation not allowlisted")
		}
		if args[1] == "mcpshka.service" {
			return errors.New("mcpshka.service mutation reserved for guarded updater")
		}
		return nil
	case "is-active", "is-enabled":
		if len(args) != 2 || !validUnit(args[1]) || !statusReadable(cfg, args[1]) {
			return errors.New("systemd status unit not allowlisted")
		}
		return nil
	case "show":
		if len(args) != 4 || args[1] != "--no-pager" || !strings.HasPrefix(args[2], "--property=") {
			return errors.New("unsupported systemctl show form")
		}
		if !safeSystemdProperties(strings.TrimPrefix(args[2], "--property=")) {
			return errors.New("unsafe systemctl property request")
		}
		if !validUnit(args[3]) || !statusReadable(cfg, args[3]) {
			return errors.New("systemd status unit not allowlisted")
		}
		return nil
	default:
		return fmt.Errorf("unsupported systemctl operation %q", args[0])
	}
}

// statusReadable admits the configured units and the fixed units the health
// layer reads (systemdsvc.HealthUnits) and the units an executed approved
// plan declared it installs; journals add only the health and own units.
func statusReadable(cfg Config, unit string) bool {
	return contains(cfg.SystemdStatus, unit) || slices.Contains(systemdsvc.HealthUnits, unit) || systemdsvc.NetworkStatusUnit(unit) || unitOwned(unit) || systemdsvc.OwnTransientUnit(unit)
}

var allowedSystemdProperties = map[string]bool{
	"Id": true, "Requires": true, "Wants": true, "After": true, "Before": true,
	"LoadState": true, "ActiveState": true, "SubState": true, "UnitFileState": true,
	"MainPID": true, "NRestarts": true, "ExecMainStatus": true, "ExecMainCode": true,
	"Result": true, "StatusText": true,
}

func safeSystemdProperties(raw string) bool {
	parts := strings.Split(raw, ",")
	if len(parts) == 0 || len(parts) > 32 {
		return false
	}
	for _, p := range parts {
		if !allowedSystemdProperties[p] {
			return false
		}
	}
	return true
}

func validateJournalctl(cfg Config, args []string) error {
	unit := ""
	seenCursor := false
	seenSince := false
	for _, arg := range args {
		switch {
		case arg == "--no-pager", arg == "--show-cursor":
		case arg == "--output=short-iso-precise":
		case strings.HasPrefix(arg, "--unit="):
			if unit != "" {
				return errors.New("duplicate journal unit")
			}
			unit = strings.TrimPrefix(arg, "--unit=")
		case strings.HasPrefix(arg, "--since=@"):
			if seenSince || seenCursor {
				return errors.New("invalid journal time/cursor combination")
			}
			seenSince = true
			if _, err := strconv.ParseInt(strings.TrimPrefix(arg, "--since=@"), 10, 64); err != nil {
				return errors.New("invalid journal since")
			}
		case strings.HasPrefix(arg, "--lines="):
			n, err := strconv.Atoi(strings.TrimPrefix(arg, "--lines="))
			if err != nil || n < 1 || n > 500 {
				return errors.New("invalid journal lines")
			}
		case strings.HasPrefix(arg, "--after-cursor="):
			if seenSince || seenCursor {
				return errors.New("invalid journal time/cursor combination")
			}
			seenCursor = true
			v := strings.TrimPrefix(arg, "--after-cursor=")
			if v == "" || len(v) > 1024 || strings.ContainsAny(v, "\x00\r\n") {
				return errors.New("invalid journal cursor")
			}
		default:
			return fmt.Errorf("unsupported journal argument %q", arg)
		}
	}
	// Journals follow the health surface too: diagd.service was readable by
	// status and health but its journal was refused (DIAG ACTIVE-08, MCP-123).
	// Network units and arbitrary journals stay closed.
	if !validUnit(unit) || (!contains(cfg.SystemdStatus, unit) && !slices.Contains(systemdsvc.HealthUnits, unit) && !unitOwned(unit) && !systemdsvc.OwnTransientUnit(unit)) {
		return errors.New("journal unit not allowlisted")
	}
	return nil
}

func validateDocker(cfg Config, args []string) error {
	if len(args) == 0 {
		return errors.New("missing docker operation")
	}
	switch args[0] {
	case "ps":
		if len(args) == 5 && args[1] == "-a" && args[2] == "--no-trunc" && args[3] == "--format" && args[4] == "{{json .}}" {
			if len(cfg.DockerRead) == 0 {
				return errors.New("Docker read allowlist is empty; configure MCPSHKA_DOCKER_READ_CONTAINERS and refresh the broker: HOLD")
			}
			return nil
		}
	case "inspect":
		if len(args) == 4 && args[1] == "--format" && validContainer(args[3]) && contains(cfg.DockerRead, args[3]) && safeDockerTemplate(args[2]) {
			return nil
		}
	case "stats":
		if len(args) == 5 && args[1] == "--no-stream" && args[2] == "--format" && args[3] == "{{json .}}" && validContainer(args[4]) && contains(cfg.DockerRead, args[4]) {
			return nil
		}
	case "logs":
		if len(args) == 6 && args[1] == "--since" && validDurationSeconds(args[2]) &&
			args[3] == "--tail" && validTail(args[4]) && validContainer(args[5]) && contains(cfg.DockerRead, args[5]) {
			return nil
		}
	case "start":
		if len(args) == 2 && validContainer(args[1]) && contains(cfg.DockerMutation, args[1]) {
			return nil
		}
	case "stop", "restart":
		if len(args) == 4 && args[1] == "--time" && args[2] == "10" && validContainer(args[3]) {
			allowed := contains(cfg.DockerMutation, args[3]) || (args[0] == "restart" && contains(cfg.DockerRestart, args[3]))
			if allowed {
				return nil
			}
		}
	}
	return fmt.Errorf("unsupported docker arguments: %q", args)
}

func validateSystemdRun(args []string) error {
	if len(args) < 7 {
		return errors.New("unsupported systemd-run form")
	}
	if !strings.HasPrefix(args[0], "--unit=") ||
		args[1] != "--collect" ||
		args[2] != "--no-block" ||
		args[3] != "--property=Type=oneshot" ||
		args[5] != "--property=UMask=0077" {
		return errors.New("unsupported systemd-run form")
	}

	unit := strings.TrimPrefix(args[0], "--unit=")
	helper := args[6]
	switch helper {
	case "/usr/local/libexec/mcpshka-self-deploy":
		if len(args) != 13 ||
			(args[4] != "--property=TimeoutStartSec=120s" && args[4] != "--property=TimeoutStartSec=300s") ||
			args[7] != "deploy" {
			return errors.New("unsupported self-deploy transient")
		}
		id := args[8]
		if !validTransientID(id) || unit != "mcpshka-deploy-"+id {
			return errors.New("invalid self-deploy identity")
		}
		candidate := filepath.Clean(args[9])
		if filepath.Dir(candidate) != "/root/repos/mcpshka/bin" ||
			!strings.HasPrefix(filepath.Base(candidate), "mcpshka-") ||
			!strings.HasSuffix(filepath.Base(candidate), ".candidate") {
			return errors.New("invalid self-deploy candidate")
		}
		if !validBareVersion(args[10]) || !validBareVersion(args[11]) {
			return errors.New("invalid self-deploy version")
		}
		if filepath.Clean(args[12]) != "/var/lib/mcpshka/deploys/"+id+".json" {
			return errors.New("invalid self-deploy status path")
		}
		return nil
	case "/usr/local/libexec/mcpshka-migrate-service-user":
		if len(args) != 9 || args[4] != "--property=TimeoutStartSec=120s" {
			return errors.New("unsupported service-user migration transient")
		}
		id := args[8]
		if !validTransientID(id) {
			return errors.New("invalid service-user migration identity")
		}
		switch args[7] {
		case "apply":
			if unit != "mcpshka-user-migrate-"+id {
				return errors.New("invalid service-user migration identity")
			}
		case "rollback":
			if unit != "mcpshka-user-rollback-"+id {
				return errors.New("invalid service-user rollback identity")
			}
		default:
			return errors.New("unsupported service-user migration mode")
		}
		return nil
	default:
		return errors.New("unsupported systemd-run helper")
	}
}

func validTransientUnit(unit, prefix string) bool {
	if !strings.HasPrefix(unit, prefix) {
		return false
	}
	return validTransientID(strings.TrimPrefix(unit, prefix))
}

func validTransientID(id string) bool {
	if len(id) < 8 || len(id) > 64 {
		return false
	}
	for _, r := range id {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || r == '-' {
			continue
		}
		return false
	}
	return true
}

func validBareVersion(v string) bool {
	if v == "" || len(v) > 64 {
		return false
	}
	for _, r := range v {
		if r == ' ' || r == '\t' || r == '\r' || r == '\n' || r == '/' || r == '\\' {
			return false
		}
	}
	return true
}

func validateDiagTraffic(args []string) error {
	if len(args) == 0 {
		return errors.New("missing diag traffic operation")
	}
	switch args[0] {
	case "start":
		if len(args) != 9 ||
			args[1] != "--client" ||
			args[3] != "--mac" ||
			args[5] != "--duration" ||
			args[7] != "--root" ||
			filepath.Clean(args[8]) != diagTrafficRunsRoot {
			return errors.New("unsupported diag traffic start form")
		}
		if strings.Contains(args[2], ":") {
			return errors.New("diag traffic client must use dotted IPv4 form")
		}
		ip := net.ParseIP(args[2])
		if ip == nil || ip.To4() == nil || !ip.IsPrivate() || ip.IsLoopback() || ip.IsMulticast() || ip.IsUnspecified() {
			return errors.New("diag traffic client must be private unicast IPv4")
		}
		if len(args[4]) != 17 || strings.Count(args[4], ":") != 5 {
			return errors.New("invalid diag traffic MAC")
		}
		mac, err := net.ParseMAC(args[4])
		if err != nil || len(mac) != 6 || mac[0]&1 != 0 {
			return errors.New("invalid diag traffic MAC")
		}
		allZero := true
		for _, b := range mac {
			if b != 0 {
				allZero = false
				break
			}
		}
		if allZero {
			return errors.New("invalid diag traffic MAC")
		}
		duration, err := strconv.Atoi(args[6])
		if err != nil || duration < 10 || duration > 900 {
			return errors.New("diag traffic duration must be 10..900 seconds")
		}
		return nil
	case "status", "report":
		if len(args) != 6 ||
			args[1] != "--run" ||
			!validDiagTrafficRunID(args[2]) ||
			args[3] != "--root" ||
			filepath.Clean(args[4]) != diagTrafficRunsRoot ||
			args[5] != "--json" {
			return errors.New("unsupported diag traffic read form")
		}
		return nil
	default:
		return fmt.Errorf("unsupported diag traffic operation %q", args[0])
	}
}

func validDiagTrafficRunID(v string) bool {
	if len(v) != 25 || v[8] != 'T' || v[15] != 'Z' || v[16] != '-' {
		return false
	}
	for i := 0; i < 16; i++ {
		if i == 8 || i == 15 {
			continue
		}
		if v[i] < '0' || v[i] > '9' {
			return false
		}
	}
	for i := 17; i < len(v); i++ {
		if !((v[i] >= '0' && v[i] <= '9') || (v[i] >= 'a' && v[i] <= 'f')) {
			return false
		}
	}
	return true
}

func validateRootOwnedExecutable(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return errors.New("helper must be an executable regular non-symlink file")
	}
	if info.Mode().Perm()&0022 != 0 {
		return errors.New("helper must not be group/world writable")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return errors.New("helper must be owned by root")
	}
	return nil
}

// validateRootOwnedTool accepts a tool installed as a symlink into a
// versioned directory (/usr/local/bin/rclone -> diag-tools/rclone-1.75.1):
// the link, its target and every directory on the target's path must be
// root-owned and not group/world writable, so no one else can swap it.
func validateRootOwnedTool(path string) error {
	if err := rootOwnedNotWritable(path, true); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if err := validateRootOwnedExecutable(real); err != nil {
		return err
	}
	for dir := filepath.Dir(real); ; dir = filepath.Dir(dir) {
		if err := rootOwnedNotWritable(dir, false); err != nil {
			return err
		}
		if dir == "/" {
			return nil
		}
	}
}

func rootOwnedNotWritable(path string, link bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != 0 {
		return errors.New(path + " must be owned by root")
	}
	// A symlink's own mode bits are meaningless; directories and files must
	// not be writable by group or others.
	if !(link && info.Mode()&os.ModeSymlink != 0) && info.Mode().Perm()&0022 != 0 {
		return errors.New(path + " must not be group/world writable")
	}
	return nil
}

func safeDockerTemplate(v string) bool {
	switch v {
	case "{{json .State}}":
		return true
	case "{{json .Id}}\n{{json .Config.Image}}\n{{json .HostConfig.RestartPolicy.Name}}\n{{json .Config.Labels}}\n{{json .NetworkSettings.Networks}}\n{{json .Mounts}}":
		return true
	default:
		return false
	}
}

func validDurationSeconds(v string) bool {
	if !strings.HasSuffix(v, "s") {
		return false
	}
	n, err := strconv.Atoi(strings.TrimSuffix(v, "s"))
	return err == nil && n >= 1 && n <= 86400
}

func validTail(v string) bool {
	n, err := strconv.Atoi(v)
	return err == nil && n >= 1 && n <= 500
}

func validUnit(name string) bool {
	if len(name) < len("a.service") || len(name) > 128 ||
		!strings.HasSuffix(name, ".service") || strings.HasPrefix(name, "-") {
		return false
	}
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') || r == '@' || r == '_' ||
			r == '-' || r == '.' || r == ':' {
			continue
		}
		return false
	}
	return true
}

func validContainer(name string) bool {
	if len(name) < 1 || len(name) > 128 {
		return false
	}
	for i, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			continue
		}
		if i > 0 && (r == '_' || r == '-' || r == '.') {
			continue
		}
		return false
	}
	return true
}

func contains(items []string, want string) bool {
	for _, item := range items {
		if item == want {
			return true
		}
	}
	return false
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) > remaining {
			_, _ = b.buf.Write(p[:remaining])
		} else {
			_, _ = b.buf.Write(p)
		}
	}
	if n > remaining {
		b.truncated = true
	}
	return n, nil
}

func (b *limitedBuffer) Bytes() []byte {
	return append([]byte(nil), b.buf.Bytes()...)
}

func ConfigPathFromEnv() string {
	if v := strings.TrimSpace(os.Getenv("MCPSHKA_BROKER_CONFIG")); v != "" {
		return filepath.Clean(v)
	}
	return DefaultConfigPath
}

func validateStateBackup(args []string) error {
	if len(args) != 2 || len(args[1]) != 32 {
		return errors.New("invalid state backup operation")
	}
	switch args[0] {
	case "start", "probe", "restore":
	default:
		return errors.New("unsupported state backup action")
	}
	for _, c := range args[1] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return errors.New("invalid backup identity")
		}
	}
	return nil
}

func validateCodexBridge(args []string) error {
	if len(args) != 2 || len(args[1]) > 12000 || !json.Valid([]byte(args[1])) {
		return errors.New("invalid Codex request")
	}
	switch args[0] {
	case "sessions_list", "session_read", "task_submit", "task_status", "task_cancel":
	default:
		return errors.New("unsupported Codex action")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args[1]), &fields); err != nil || fields == nil {
		return errors.New("Codex object required")
	}
	return nil
}

func validateRescue(args []string) error {
	if len(args) == 1 && args[0] == "status" {
		return nil
	}
	var id string
	if len(args) == 2 && args[0] == "status" {
		id = args[1]
	} else if len(args) == 3 && args[0] == "start" {
		switch args[1] {
		case "reconnect", "restart", "rollback":
		default:
			return errors.New("unsupported rescue mode")
		}
		id = args[2]
	} else {
		return errors.New("unsupported rescue request")
	}
	if len(id) != 32 {
		return errors.New("invalid rescue identity")
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return errors.New("invalid rescue identity")
		}
	}
	return nil
}
