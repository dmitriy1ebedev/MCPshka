// Package releaseworker is the root release worker: it proves the sealed
// receipt against the protected main and starts the install helper. Kept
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
)

// Store is the protected Git parent that holds the integrated main.
var Store = "/root/repos/mcpshka-controlled"

// HelperTarget is where the coordinated-upgrade helper is installed.
var HelperTarget = "/usr/local/libexec/mcpshka-coordinated-upgrade"

var versionRE = regexp.MustCompile(`^0\.[0-9]{1,4}\.[0-9]{1,6}$`)

// Unit is the transient unit of one version's apply helper.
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
// release-card-rollback (0.20, M1) returns to the immediate predecessor
// 0.X.(Y-1) under the same window; the helper refuses any other target.
//
// RunWorker runs as root in its own unit (the broker's sandbox hides /root):
// it checks the sealed receipt against the protected main, stages the plan
// and starts the coordinated-upgrade helper (moved out of rootbroker, 0.27.0).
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
		if current == version {
			return nil, errors.New("requested version is already running; reconcile release_apply_status: HOLD")
		}
		if checkOnly {
			return json.Marshal(releaseapply.WorkerResult{Version: version, Commit: receipt.SourceSHA, Controller: receipt.BinarySHA, Broker: receipt.BrokerSHA, TestKind: receipt.TestEvidence.Kind, State: "EVIDENCE_VERIFIED", Origin: origin})
		}
	}
	plan, err := releaseapply.Stage(version, current, receipt.Tree, images, files)
	if err != nil {
		return nil, err
	}
	helper := releaseapply.StagedHelper(version)
	check := exec.CommandContext(ctx, "/usr/bin/python3", "-I", helper, "--version", version, "--check")
	check.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C.UTF-8"}
	if out, err := check.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("coordinated check refused: %.1024s", bytes.TrimSpace(out))
	}
	goCheck := shadowCheck(version, helper)
	if err := releaseapply.RotateHelper(HelperTarget, files["coordinated-upgrade.py"]); err != nil {
		return nil, err
	}
	unit := Unit(version)
	// Seal the report before the helper can restart our broker/pipe.
	raw, err := json.Marshal(releaseapply.WorkerResult{Version: version, Commit: receipt.SourceSHA, Controller: receipt.BinarySHA, Broker: receipt.BrokerSHA,
		TestKind: receipt.TestEvidence.Kind, OperationID: plan["operation_id"].(string), Unit: unit, State: "APPLYING", Origin: origin, GoCheck: goCheck})
	if err != nil {
		return nil, err
	}
	if err = releaseapply.SaveResult(version, raw); err != nil {
		return nil, fmt.Errorf("apply report not saved; helper not started: %w", err)
	}
	apply := transientunit.CommandContext(ctx, "/usr/bin/systemd-run", "--unit="+unit, "--collect", "--no-block", "--quiet",
		"--property=Type=oneshot", "/usr/bin/python3", "-I", helper, "--version", version, "--apply")
	apply.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	if output, launchErr := apply.CombinedOutput(); launchErr != nil {
		failed, _ := json.Marshal(map[string]string{"state": "HOLD", "version": version, "unit": unit, "reason": fmt.Sprintf("apply launch failed: %.1024s", bytes.TrimSpace(output))})
		saveErr := releaseapply.SaveResult(version, failed)
		return nil, fmt.Errorf("apply not started: %w (report: %v)", launchErr, saveErr)
	}
	return raw, err
}

// shadowCheck runs the Go installer's check on the plan Python just accepted
// (R-7 stage 1). Its verdict is only reported: Python still decides and applies.
var shadowCheck = func(version, helper string) string {
	u := upgrader.Upgrader{P: upgrader.Host, S: upgrader.HostSys(upgrader.Host), Version: version, HelperSource: helper}
	if _, err := u.Run(true); err != nil {
		return fmt.Sprintf("%.300s", err)
	}
	return "READY"
}
