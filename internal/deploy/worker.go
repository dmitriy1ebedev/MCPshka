package deploy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"syscall"
	"time"

	"mcpshka/internal/executor"
	"mcpshka/internal/releaseapply"
	"mcpshka/internal/releaseprep"
	"mcpshka/internal/upgrader"
)

const deployRoot = "/var/lib/mcpshka/deploys"

// RunWorker is started only by the operator's fixed broker systemd-run form.
func RunWorker(ctx context.Context, args []string) (err error) {
	if os.Geteuid() != 0 || len(args) != 5 || !fenceDeploymentID.MatchString(args[0]) ||
		!upgrader.VersionRE.MatchString(args[2]) || !upgrader.VersionRE.MatchString(args[3]) ||
		args[4] != filepath.Join(deployRoot, args[0]+".json") || filepath.Dir(args[1]) != upgrader.Host.Bin {
		return upgrader.Hold("invalid paired deployment request")
	}
	id, candidate, version, current, statusPath := args[0], args[1], args[2], args[3], args[4]
	unfenced := func() error {
		if err := validateFenceDir(); os.IsNotExist(err) {
			return nil
		} else if err != nil {
			return err
		}
		_, err := os.Lstat(filepath.Join(deploymentFences, id+".json"))
		if !os.IsNotExist(err) {
			return upgrader.Hold("deployment is fenced or fence is unreadable")
		}
		return nil
	}
	if err := unfenced(); err != nil {
		return err
	}
	status, err := (&Service{stateDir: deployRoot}).Status(id)
	if err != nil || status.State != "accepted" || status.TargetVersion != version || status.CurrentVersion != current {
		return upgrader.Hold("deployment has no matching pending receipt")
	}
	status.State = "failed"
	defer func() {
		if status.State == "accepted" || unfenced() != nil {
			return
		}
		status.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
		err = errors.Join(err, writeWorkerStatus(statusPath, status))
	}()
	pins, err := pairedPlan(candidate)
	if err != nil || pins.Version != version || pins.CurrentVersion != current ||
		candidate != filepath.Join(upgrader.Host.Bin, "mcpshka-"+version+"."+pins.Controller[:12]+".candidate") {
		return upgrader.Hold("deployment differs from the paired release plan")
	}
	receipt, err := upgrader.Read(candidate+".ci-receipt.json", upgrader.AnyOwner, 16384)
	if err != nil {
		return err
	}
	proof, err := validateSource(ctx, id, pins, receipt)
	if err != nil {
		return err
	}
	installed, err := releaseapply.CurrentVersion(upgrader.VersionRE.MatchString)
	if err != nil || installed != current {
		return upgrader.Hold("running controller version differs from the paired release plan")
	}
	broker := filepath.Join(upgrader.Host.Bin, "mcpshka-broker-"+version+"."+pins.Broker[:12]+".candidate")
	images := map[string][]byte{}
	for _, image := range []struct{ kind, path, sha string }{
		{"controller", candidate, pins.Controller}, {"broker", broker, pins.Broker},
		{"installed controller", upgrader.Host.Controller, pins.CurrentController},
		{"installed broker", upgrader.Host.Broker, pins.CurrentBroker},
	} {
		owner := 0
		if filepath.Dir(image.path) == upgrader.Host.Bin {
			owner = upgrader.AnyOwner
		}
		raw, err := upgrader.Read(image.path, owner, 128<<20)
		if err != nil || upgrader.SHA(raw) != image.sha {
			return upgrader.Hold("%s image hash differs from the plan", image.kind)
		}
		if owner == upgrader.AnyOwner {
			images[image.kind] = raw
		}
	}
	plan, planSHA, err := releaseapply.Stage(version, current, pins.Tree, images)
	if err != nil {
		return err
	}
	if plan.CurrentController != pins.CurrentController || plan.CurrentBroker != pins.CurrentBroker {
		return upgrader.Hold("installed pair changed during staging")
	}
	u := upgrader.Upgrader{P: upgrader.Host, S: upgrader.HostSys(upgrader.Host), Version: version, PlanSHA: planSHA}
	u.Preflight = func() error {
		if err := unfenced(); err != nil {
			return err
		}
		running := status
		running.State = "running"
		return writeWorkerStatus(statusPath, running)
	}
	proof.Operation = plan.OperationID
	if err := saveSourceProof(proof); err != nil {
		if os.IsExist(err) {
			status.State = "accepted"
		}
		return err
	}
	// Give the acceptance response time to reach the client before stopping the controller.
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return ctx.Err()
	}
	result, err := u.Run(false)
	if err != nil {
		observed, _ := u.Status()
		switch {
		case observed["state"] == "ROLLED_BACK":
			status.State, status.InstalledVersion, status.RollbackVersion = "rolled_back", current, current
		case observed == nil || slices.Contains([]any{"SWAPPING", "SWAPPED", "VERIFYING", "APPLY_FAILED", "ROLLBACK_INTENT", "ROLLBACK_FAILED", "SUCCEEDED"}, observed["last_phase"]):
			status.State, status.RollbackVersion = "rollback_failed", current
		}
		return err
	}
	status.Cleanup, _ = result["cleanup"].(map[string]any)
	checks, _ := result["smoke_checks"].([]string)
	status.ExternalDNS, status.ExternalHTTPS = "unavailable", "unavailable"
	if slices.Contains(checks, "dns") {
		status.ExternalDNS = "available"
	}
	if slices.Contains(checks, "outbound_https") {
		status.ExternalHTTPS = "available"
	}
	status.State, status.InstalledVersion, status.RollbackVersion = "succeeded", version, current
	return nil
}

func pairedPlan(candidate string) (releaseprep.Plan, error) {
	raw, err := upgrader.Read(candidate+".release-plan.json", upgrader.AnyOwner, 16384)
	if err != nil {
		return releaseprep.Plan{}, err
	}
	return releaseprep.ParsePlan(raw)
}

func validateSource(ctx context.Context, id string, p releaseprep.Plan, raw []byte) (sourceProof, error) {
	source, local, err := p.ValidateReceipt(raw)
	if err != nil {
		return sourceProof{}, err
	}
	if p.CIRun == 0 {
		sealed, err := executor.LocalReleaseReceipt(ctx, local.BuildPermit, local.TestEvidence.ID)
		if err != nil || !reflect.DeepEqual(local, sealed) {
			return sourceProof{}, upgrader.Hold("local release differs from sealed executor evidence")
		}
		if err := releaseapply.CheckCardReceipt(local.TestEvidence.Kind, local.Kind, local.StoreID, local.CardVersion, local.StoreID, p.Version, p.CurrentVersion); err != nil {
			return sourceProof{}, err
		}
	}
	return newSourceProof(id, source, p), nil
}

func newSourceProof(id, source string, p releaseprep.Plan) sourceProof {
	return sourceProof{Schema: "mcpshka.production-source/v1", Deployment: id, SourceSHA: source,
		Tree: p.Tree, SourceDigest: p.SourceDigest, Version: p.Version, CIRun: p.CIRun,
		Controller: p.Controller, Broker: p.Broker, Receipt: p.ReceiptSHA}
}

func writeWorkerStatus(path string, status Status) error {
	group, err := user.LookupGroup("mcpshka")
	if _, missing := err.(user.UnknownGroupError); missing {
		return writeStatusOwned(path, status, false, -1)
	}
	if err != nil {
		return err
	}
	gid, err := strconv.Atoi(group.Gid)
	if err != nil {
		return err
	}
	return writeStatusOwned(path, status, false, gid)
}

func privateDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path || !ok || st.Uid != 0 || !info.IsDir() || info.Mode().Perm() != 0700 {
		return fmt.Errorf("unsafe root directory %s: HOLD", path)
	}
	return nil
}
