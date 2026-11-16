package rootbroker

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mcpshka/internal/releaseapply"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpshka/internal/executor"
)

// release-apply SESSION OWNER VERSION STORE BUILD_PERMIT TEST_PERMIT installs
// a paired release under the owner's Face ID window instead of the owner
// running apply-release.sh over SSH (every release until 0.1.172 needed it).
//
// Nothing the service user wrote is trusted: the commit, tree and image
// hashes come from the root-sealed local release receipt, which also binds a
// successful fenced test of the same commit; the commit must be the
// protected store's main (integrated and reviewed); the images are the
// root-owned build artifacts; the coordinated-upgrade helper, release gate
// and guarded helper are read from that commit in the protected store. The
// root worker then writes the same plan bootstrap-stage.py writes, runs the
// helper's --check and starts its --apply in its own unit, which restarts
// this broker and rolls both binaries back itself if health fails.

var (
	releaseApplyBin     = "/root/repos/mcpshka/bin"
	releaseApplyUpgrade = "/root"
	releaseApplyStore   = "/root/repos/mcpshka-controlled"
	releaseHelperTarget = "/usr/local/libexec/mcpshka-coordinated-upgrade"
	releaseVersion      = regexp.MustCompile(`^0\.[0-9]{1,4}\.[0-9]{1,6}$`)
)

func validateReleaseApply(args []string) error {
	if len(args) != 7 || args[0] != "release-apply" || !validHex(args[1], 32) || !safeOwner(args[2]) || args[2] == "local-stdio" ||
		!releaseVersion.MatchString(args[3]) || !validHex(args[4], 32) || !validHex(args[5], 32) || !validHex(args[6], 32) {
		return errors.New("release-apply requires session, owner, version, store, build permit and test permit")
	}
	return nil
}

func releaseApplyUnit(version string) string {
	return "mcpshka-release-apply-" + strings.ReplaceAll(version, ".", "")
}

func runReleaseApply(ctx context.Context, args []string) ([]byte, error) {
	if err := validateReleaseApply(args); err != nil {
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
	unit := releaseApplyUnit(args[3]) + "-stage"
	command := []string{"--unit=" + unit, "--collect", "--wait", "--pipe", "--quiet",
		"--property=Type=exec", "--property=User=root", "--property=Group=root", "--property=UMask=0077",
		"--property=RuntimeMaxSec=150s", "--property=MemoryMax=512M", "--property=CPUQuota=100%", "--property=TasksMax=32",
		"--property=Nice=5", "--property=RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6",
		"/usr/local/libexec/mcpshka-broker", "release-apply-worker", args[3], args[4], args[5], args[6]}
	child, cancel := context.WithTimeout(ctx, 170*time.Second)
	defer cancel()
	cmd := exec.CommandContext(child, "/usr/bin/systemd-run", command...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	out := &limitedBuffer{limit: 16 << 10}
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stdout, cmd.Stderr = out, stderr
	started := time.Now()
	if err := cmd.Run(); err != nil || out.truncated || !json.Valid(out.Bytes()) {
		if raw, ok := releaseapply.Result(args[3], started); ok {
			return raw, nil // the apply restarted us before the pipe delivered
		}
		return nil, fmt.Errorf("release apply staging failed (%v), nothing installed unless %s exists; inspect unit %s: %.2048s", err, releaseApplyUnit(args[3]), unit, bytes.TrimSpace(stderr.Bytes()))
	}
	return out.Bytes(), nil
}

// ReleaseApplyResult is what the root worker reports.
type ReleaseApplyResult struct {
	Version     string `json:"version"`
	Commit      string `json:"commit"`
	Controller  string `json:"controller_sha256"`
	Broker      string `json:"broker_sha256"`
	TestKind    string `json:"test_evidence"`
	OperationID string `json:"operation_id"`
	Unit        string `json:"unit"`
	State       string `json:"state"`
}

// RunReleaseApplyWorker runs as root in its own unit (the broker's sandbox
// hides /root).
func RunReleaseApplyWorker(args []string) ([]byte, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("release apply worker must run as root")
	}
	if len(args) != 4 || !releaseVersion.MatchString(args[0]) || !validHex(args[1], 32) || !validHex(args[2], 32) || !validHex(args[3], 32) {
		return nil, errors.New("release apply worker arguments")
	}
	version, store, build, test := args[0], args[1], args[2], args[3]
	ctx, cancel := context.WithTimeout(context.Background(), 140*time.Second)
	defer cancel()
	receipt, err := executor.LocalReleaseReceipt(ctx, build, test)
	if err != nil {
		return nil, fmt.Errorf("sealed release receipt: %w", err)
	}
	gitDir := filepath.Join(releaseApplyStore, store+".git")
	protected := func(a ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"--git-dir=" + gitDir}, a...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "HOME=/nonexistent"}
		return cmd.Output()
	}
	main, err := protected("rev-parse", "--verify", "main^{commit}")
	if err != nil || strings.TrimSpace(string(main)) != receipt.SourceSHA {
		return nil, errors.New("the built commit is not the protected main: integrate it first: HOLD")
	}
	server, err := protected("show", receipt.SourceSHA+":internal/mcpserver/server.go")
	if err != nil || !bytes.Contains(server, []byte(`const Version = "`+version+`"`)) {
		return nil, fmt.Errorf("commit %s is not version %s: HOLD", receipt.SourceSHA[:12], version)
	}
	files := map[string][]byte{}
	for _, name := range []string{"coordinated-upgrade.py", "release-gate.py", "self-deploy.sh"} {
		if files[name], err = protected("show", receipt.SourceSHA+":packaging/native/"+name); err != nil || len(files[name]) == 0 {
			return nil, fmt.Errorf("protected %s unreadable: HOLD", name)
		}
	}
	artifacts := filepath.Join(executor.AuthorityRoot, "release-artifacts", build)
	images := map[string][]byte{}
	for name, want := range map[string]string{"controller": receipt.BinarySHA, "broker": receipt.BrokerSHA} {
		raw, err := os.ReadFile(filepath.Join(artifacts, name))
		if err != nil || hexSHA(raw) != want {
			return nil, fmt.Errorf("sealed %s image differs from its receipt: HOLD", name)
		}
		images[name] = raw
	}
	current, err := releaseapply.CurrentVersion(releaseVersion.MatchString)
	if err != nil {
		return nil, err
	}
	plan, err := stageReleaseApply(version, current, receipt.Tree, images, files)
	if err != nil {
		return nil, err
	}
	helper := filepath.Join(releaseApplyUpgrade, "mcpshka-upgrade-"+version, "coordinated-upgrade.py")
	check := exec.CommandContext(ctx, "/usr/bin/python3", "-I", helper, "--version", version, "--check")
	check.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}
	if out, err := check.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("coordinated check refused: %.1024s", bytes.TrimSpace(out))
	}
	if err := rotateReleaseHelper(files["coordinated-upgrade.py"]); err != nil {
		return nil, err
	}
	// The outgoing controller becomes the rollback binary: coordinated-upgrade
	// never refreshed it, so project_verify probed 0.1.166 after 0.1.172
	// (BUG-20261023-68).
	if cur, err := os.ReadFile("/usr/local/bin/mcpshka"); err == nil && hexSHA(cur) == plan["current_controller_sha256"] {
		if err := writeRootFile("/usr/local/bin/mcpshka.previous", cur, 0o755); err != nil {
			return nil, fmt.Errorf("rollback binary not refreshed: %w", err)
		}
	}
	unit := releaseApplyUnit(version)
	// Seal the report before the helper can restart our broker/pipe.
	raw, err := json.Marshal(ReleaseApplyResult{Version: version, Commit: receipt.SourceSHA, Controller: receipt.BinarySHA, Broker: receipt.BrokerSHA,
		TestKind: receipt.TestEvidence.Kind, OperationID: plan["operation_id"].(string), Unit: unit, State: "APPLYING"})
	if err != nil {
		return nil, err
	}
	if err = releaseapply.SaveResult(version, raw); err != nil {
		return nil, fmt.Errorf("apply report not saved; helper not started: %w", err)
	}
	apply := exec.CommandContext(ctx, "/usr/bin/systemd-run", "--unit="+unit, "--collect", "--no-block", "--quiet",
		"--property=Type=oneshot", "/usr/bin/python3", "-I", helper, "--version", version, "--apply")
	apply.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	if output, launchErr := apply.CombinedOutput(); launchErr != nil {
		failed, _ := json.Marshal(map[string]string{"state": "HOLD", "version": version, "unit": unit, "reason": fmt.Sprintf("apply launch failed: %.1024s", bytes.TrimSpace(output))})
		saveErr := releaseapply.SaveResult(version, failed)
		return nil, fmt.Errorf("apply not started: %w (report: %v)", launchErr, saveErr)
	}
	return raw, err
}

// rotateReleaseHelper keeps a differing installed helper aside, as
// apply-release.sh does: the helper seals itself only where none is
// installed and holds when the installed copy differs.
func rotateReleaseHelper(helper []byte) error {
	installed, err := os.ReadFile(releaseHelperTarget)
	if errors.Is(err, os.ErrNotExist) || err == nil && hexSHA(installed) == hexSHA(helper) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.Rename(releaseHelperTarget, releaseHelperTarget+".previous-"+time.Now().UTC().Format("200601021504"))
}

func hexSHA(raw []byte) string {
	s := sha256.Sum256(raw)
	return hex.EncodeToString(s[:])
}

// stageReleaseApply writes candidates, helper and plan exactly as
// /root/mcpshka-run/bootstrap-stage.py does, all root-owned.
func stageReleaseApply(version, current, tree string, images, files map[string][]byte) (map[string]any, error) {
	paths := map[string]string{}
	for kind, prefix := range map[string]string{"controller": "mcpshka-", "broker": "mcpshka-broker-"} {
		digest := hexSHA(images[kind])
		dst := filepath.Join(releaseApplyBin, prefix+version+"."+digest[:12]+".candidate")
		if existing, err := os.ReadFile(dst); err != nil || hexSHA(existing) != digest {
			if err := writeRootFile(dst, images[kind], 0o700); err != nil {
				return nil, err
			}
		}
		paths[kind] = dst
	}
	dir := filepath.Join(releaseApplyUpgrade, "mcpshka-upgrade-"+version)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	helper := filepath.Join(dir, "coordinated-upgrade.py")
	if err := writeRootFile(helper, files["coordinated-upgrade.py"], 0o600); err != nil {
		return nil, err
	}
	installed := func(p string) string {
		raw, err := os.ReadFile(p)
		if err != nil {
			return ""
		}
		return hexSHA(raw)
	}
	planPath := filepath.Join(releaseApplyBin, "mcpshka-coordinated-release-"+version+".json")
	op := make([]byte, 16)
	if _, err := rand.Read(op); err != nil {
		return nil, err
	}
	operation := hex.EncodeToString(op)
	if raw, err := os.ReadFile(planPath); err == nil {
		var old map[string]any
		if json.Unmarshal(raw, &old) == nil {
			if id, ok := old["operation_id"].(string); ok && validHex(id, 32) {
				operation = id
			}
		}
	}
	plan := map[string]any{
		"schema": "mcpshka.coordinated-upgrade/v1", "operation_id": operation,
		"version": version, "current_version": current, "ci_run": 0, "source_tree": tree,
		"controller_sha256": hexSHA(images["controller"]), "broker_sha256": hexSHA(images["broker"]),
		"current_controller_sha256": installed("/usr/local/bin/mcpshka"),
		"current_broker_sha256":     installed("/usr/local/libexec/mcpshka-broker"),
		"controller_candidate":      paths["controller"], "broker_candidate": paths["broker"],
		"helper_sha256":          hexSHA(files["coordinated-upgrade.py"]),
		"gate_sha256":            hexSHA(files["release-gate.py"]),
		"guarded_helper_sha256":  hexSHA(files["self-deploy.sh"]),
		"current_gate_sha256":    installed("/usr/local/libexec/mcpshka-self-deploy"),
		"current_guarded_sha256": installed("/usr/local/libexec/mcpshka-self-deploy-guarded"),
	}
	raw, err := json.Marshal(plan)
	if err != nil {
		return nil, err
	}
	return plan, writeRootFile(planPath, raw, 0o600)
}

func writeRootFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".release-apply-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil || tmp.Chmod(mode) != nil || tmp.Sync() != nil || tmp.Close() != nil {
		tmp.Close()
		return fmt.Errorf("write %s", filepath.Base(path))
	}
	return os.Rename(tmp.Name(), path)
}
