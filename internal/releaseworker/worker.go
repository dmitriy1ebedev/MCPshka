// Package releaseworker is the root release worker: it proves the sealed
// receipt against the protected main and starts the Go installer. Kept
// apart from releaseapply, which brokerclient imports (0.27.0 REFACTOR).
package releaseworker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/releaseapply"
	"mcpshka/internal/transientunit"
	"mcpshka/internal/upgrader"
	"mcpshka/internal/versionbump"
)

// Store is the protected Git parent that holds the integrated main.
var Store = "/root/repos/mcpshka-controlled"

var versionRE = regexp.MustCompile(`^0\.[0-9]{1,4}\.[0-9]{1,6}$`)

// Unit is the transient unit of one version's installer.
func Unit(version string) string {
	return "mcpshka-release-apply-" + strings.ReplaceAll(version, ".", "")
}

func isHex(v string, length int) bool {
	if len(v) != length {
		return false
	}
	for _, c := range v {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// RunWorker matches the sealed build and test receipts to protected main before starting the installer.
func RunWorker(args []string, ownerConsole, checkOnly bool) ([]byte, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("release apply worker must run as root")
	}
	if len(args) != 4 || !versionRE.MatchString(args[0]) || !isHex(args[1], 32) || !isHex(args[2], 32) || !isHex(args[3], 32) {
		return nil, errors.New("release apply worker arguments")
	}
	version, store, build, test := args[0], args[1], args[2], args[3]
	ctx, cancel := context.WithTimeout(context.Background(), 140*time.Second)
	defer cancel()
	receipt, err := executor.LocalReleaseReceipt(ctx, build, test)
	if err != nil {
		return nil, fmt.Errorf("sealed release receipt: %w", err)
	}
	if ownerConsole {
		if err := releaseapply.CheckOwnerEvidence(version, receipt.TestEvidence.Kind, receipt.TestEvidence.Suites["checks (release-arm64)"]); err != nil {
			return nil, err
		}
	}
	gitDir := filepath.Join(Store, store+".git")
	protected := func(a ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "/usr/bin/git", append([]string{"--git-dir=" + gitDir}, a...)...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "HOME=/nonexistent"}
		return cmd.Output()
	}
	main, err := protected("rev-parse", "--verify", "main^{commit}")
	if err != nil || strings.TrimSpace(string(main)) != receipt.SourceSHA {
		return nil, errors.New("the built commit is not the protected main: integrate it first: HOLD")
	}
	declared, err := versionbump.Read(func(path string) ([]byte, error) { return protected("show", receipt.SourceSHA+":"+path) })
	if err != nil || declared.String() != version {
		return nil, fmt.Errorf("commit %s is not version %s: HOLD", receipt.SourceSHA[:12], version)
	}
	artifacts := filepath.Join(executor.AuthorityRoot, "release-artifacts", build)
	images := map[string][]byte{}
	for name, want := range map[string]string{"controller": receipt.BinarySHA, "broker": receipt.BrokerSHA} {
		raw, err := upgrader.Read(filepath.Join(artifacts, name), 0, 128<<20)
		if err != nil || releaseapply.HexSHA(raw) != want {
			return nil, fmt.Errorf("sealed %s image differs from its receipt: HOLD", name)
		}
		images[name] = raw
	}
	current, err := releaseapply.CurrentVersion(versionRE.MatchString)
	if err != nil {
		return nil, err
	}
	if err := releaseapply.CheckCardReceipt(receipt.TestEvidence.Kind, receipt.Kind, receipt.StoreID, receipt.CardVersion, store, version, current); err != nil {
		return nil, err
	}
	origin := ""
	if ownerConsole {
		origin = "owner_console"
	}
	if current == version {
		return nil, errors.New("requested version is already running; reconcile release_apply_status: HOLD")
	}
	plan, planSHA, err := releaseapply.Stage(version, current, receipt.Tree, images)
	if err != nil {
		return nil, err
	}
	u := upgrader.Upgrader{P: upgrader.Host, S: upgrader.HostSys(upgrader.Host), Version: version, PlanSHA: planSHA}
	if _, err := u.Run(true); err != nil {
		return nil, fmt.Errorf("coordinated check refused: %w", err)
	}
	result := releaseapply.WorkerResult{Version: version, Commit: receipt.SourceSHA, Controller: receipt.BinarySHA, Broker: receipt.BrokerSHA,
		TestKind: receipt.TestEvidence.Kind, OperationID: plan.OperationID, State: "READY", Origin: origin}
	if checkOnly {
		return json.Marshal(result)
	}
	broker, err := os.Executable()
	if err != nil {
		return nil, err
	}
	running, err := upgrader.Read(broker, 0, 128<<20)
	if err != nil || (upgrader.SHA(running) != plan.CurrentBroker && upgrader.SHA(running) != plan.Broker) {
		return nil, upgrader.Hold("installer is neither the installed broker nor the sealed candidate")
	}
	unit := Unit(version)
	result.Unit, result.State = unit, "APPLYING"
	// Seal the report before the installer restarts the broker.
	raw, err := json.Marshal(result)
	if err != nil {
		return nil, err
	}
	if err = releaseapply.SaveResult(version, raw); err != nil {
		return nil, fmt.Errorf("apply report not saved; installer not started: %w", err)
	}
	apply := transientunit.CommandContext(ctx, "/usr/bin/systemd-run", "--unit="+unit, "--collect", "--no-block", "--quiet",
		"--property=Type=oneshot", broker, "coordinated-upgrade", "--version", version, "--apply", "--plan-sha256", planSHA)
	apply.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	if output, launchErr := apply.CombinedOutput(); launchErr != nil {
		failed, _ := json.Marshal(map[string]string{"state": "HOLD", "version": version, "unit": unit, "reason": fmt.Sprintf("apply launch failed: %.1024s", bytes.TrimSpace(output))})
		saveErr := releaseapply.SaveResult(version, failed)
		return nil, fmt.Errorf("apply not started: %w (report: %v)", launchErr, saveErr)
	}
	return raw, err
}
