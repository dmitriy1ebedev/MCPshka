package rootbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"mcpshka/internal/deploy"
	"mcpshka/internal/failure"
	"mcpshka/internal/policy"
	"mcpshka/internal/projectlease"
	"mcpshka/internal/projectprofile"
	"mcpshka/internal/statestore"
	"mcpshka/internal/transientunit"
)

const legacyLeaseRepository = "/root/repos/mcpshka"

func validateLegacyLeaseRequest(args []string) error {
	if len(args) == 1 && args[0] == selfHealStalePermits {
		return nil
	}
	if len(args) != 4 || !validHex(args[1], 32) || !safeOwner(args[2]) || args[2] == "local-stdio" {
		return errors.New("invalid fixed lease recovery identity")
	}
	switch args[0] {
	case "preview-legacy-lease", "status-legacy-lease":
		if !projectlease.RecoveryRepository(args[3]) {
			return errors.New("bounded canonical registered repository required")
		}
	case "preview-interactive-fence":
		if !fenceRepairRepository(args[3]) {
			return errors.New("fixed fence repository required")
		}
	case "repair-interactive-fence":
		if _, err := decodeFenceRepairPlan(args[3]); err != nil {
			return err
		}
	case "preview-stale-permits":
		if args[3] != "all" {
			return errors.New("fixed executor authority scope required")
		}
	case "reconcile-stale-permits":
		if _, err := decodeStalePermitPlan(args[3]); err != nil {
			return err
		}
	case "preview-stale-lease":
		if !projectlease.RecoveryRepository(args[3]) {
			return errors.New("bounded canonical repository lease path required")
		}
	case "force-revoke-lease":
		if _, err := projectlease.DecodeForceResetPlan(args[3]); err != nil {
			return err
		}
	case "release-stale-lease":
		if _, err := projectlease.DecodeStaleReleasePlan(args[3]); err != nil {
			return err
		}
	case "recover-legacy-lease":
		if len(args[3]) > 8192 {
			return errors.New("lease recovery plan exceeds budget")
		}
		decoder := json.NewDecoder(bytes.NewReader([]byte(args[3])))
		decoder.DisallowUnknownFields()
		var p projectlease.RootSealedRecovery
		if decoder.Decode(&p) != nil || decoder.Decode(new(any)) != io.EOF || !projectlease.RecoveryRepository(p.Path) || p.FenceRoot != p.Path || !projectlease.RecoveryCommonDir(p.Path, p.GitCommonDir) || p.Authorization != "" || p.LeaseID == "" || p.Owner == "" || (p.ExecutionID != "" && !validHex(p.ExecutionID, 32)) || !validHash(p.RecordSHA256) || (p.WorktreeSHA256 != "" && !validHash(p.WorktreeSHA256)) || !validHex(p.SnapshotTree, 40) || !validHash(p.JournalID) || p.NewOwner != "operator-root:mcpshka-one-tree-"+p.JournalID[:16] {
			return errors.New("invalid pinned project lease recovery plan")
		}
	default:
		return errors.New("unsupported lease recovery action")
	}
	return nil
}

func legacyLeaseServiceArgs(args []string) (string, []string, error) {
	if err := validateLegacyLeaseRequest(args); err != nil {
		return "", nil, err
	}
	var legacyDir, rescueDir string
	switch args[0] {
	case "recover-legacy-lease":
		var p projectlease.RootSealedRecovery
		if err := json.Unmarshal([]byte(args[3]), &p); err != nil {
			return "", nil, err
		}
		legacyDir = p.GitCommonDir
	case "force-revoke-lease":
		p, _ := projectlease.DecodeForceResetPlan(args[3])
		rescueDir = p.GitCommonDir
	case "release-stale-lease":
		p, _ := projectlease.DecodeStaleReleasePlan(args[3])
		rescueDir = p.GitCommonDir
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return "", nil, err
	}
	unit, command := transientunit.LeaseRecoveryArgs(args, raw, legacyDir, rescueDir)
	return unit, command, nil
}

type leaseRecoveryRefusal struct {
	Refusal *failure.Error `json:"lease_recovery_refusal"`
}

func recoveryWorkerRefusal(err error) ([]byte, error) {
	if refusal := failure.Details(err); refusal != nil && refusal.NoEffect {
		return json.Marshal(leaseRecoveryRefusal{Refusal: refusal})
	}
	return nil, err
}

func recoveryWorkerResponse(raw []byte) ([]byte, error) {
	var result leaseRecoveryRefusal
	if json.Unmarshal(raw, &result) == nil && result.Refusal != nil && result.Refusal.NoEffect {
		return nil, result.Refusal
	}
	return raw, nil
}

func leaseRecoveryReadOnly(action string) bool {
	return strings.HasPrefix(action, "preview-") || strings.HasPrefix(action, "status-")
}

// PID1 grants these paths only to the fixed worker; the broker keeps its sandbox.
func runAdministrativeLeaseRecovery(ctx context.Context, args []string) ([]byte, error) {
	unit, command, err := legacyLeaseServiceArgs(args)
	if err != nil {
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
	cmd := brokerCommand(ctx, "/usr/bin/systemd-run", command...)
	out := &limitedBuffer{limit: 65536}
	cmd.Stdout = out
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		if leaseRecoveryReadOnly(args[0]) {
			refusal := failure.RejectedAs(failure.EvidenceMissing, "LEASE_RECOVERY_OBSERVATION_FAILED", "rootbroker.lease_recovery",
				fmt.Sprintf("could not observe lease recovery worker %s: %s", unit, strings.TrimSpace(string(stderr.Bytes()))), nil)
			refusal.NextSafeAction = failure.Action{Tool: "health_snapshot", Arguments: map[string]any{}}
			return nil, refusal
		}
		return nil, fmt.Errorf("lease recovery worker outcome UNKNOWN; inspect unit %s and current holder; do not replay: %w: %s", unit, err, stderr.Bytes())
	}
	if out.truncated || !json.Valid(out.Bytes()) {
		return nil, errors.New("invalid lease recovery worker result: UNKNOWN")
	}
	return recoveryWorkerResponse(out.Bytes())
}

// The worker revalidates the live grant under the existing lock before any CAS.
func RunLegacyLeaseWorker(args []string) ([]byte, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("root lease recovery worker required")
	}
	if err := validateLegacyLeaseRequest(args); err != nil {
		return nil, err
	}
	if args[0] == "preview-legacy-lease" || args[0] == "status-legacy-lease" || args[0] == "recover-legacy-lease" {
		root := args[3]
		if args[0] == "recover-legacy-lease" {
			var p projectlease.RootSealedRecovery
			if err := json.Unmarshal([]byte(root), &p); err != nil {
				return nil, err
			}
			root = p.Path
		}
		db, err := statestore.Active("/var/lib/mcpshka")
		if err != nil {
			return nil, err
		}
		if err := projectprofile.RecoveryAuthority(root, db); err != nil {
			return nil, err
		}
	}
	// Recovery checks deployment activity; a retired historical deployment
	// needs root attestation, and this worker is the root broker itself.
	deploy.UseRootHistoricalProof(runHistoricalFenceProof)
	var out any
	var err error
	switch args[0] {
	case "preview-legacy-lease":
		out, err = adminLegacyLeasePreview(args, time.Now())
	case "status-legacy-lease":
		out, err = adminLegacyLeaseStatus(args, time.Now())
	case "recover-legacy-lease":
		out, err = adminLegacyLeaseRecover(args, time.Now())
	case "preview-interactive-fence", "repair-interactive-fence":
		out, err = adminInteractiveFence(args, time.Now())
	case "preview-stale-permits", "reconcile-stale-permits":
		out, err = adminStalePermits(args, time.Now())
	case selfHealStalePermits:
		out, err = selfHealStalePermitsWorker()
	case "preview-stale-lease", "release-stale-lease", "force-revoke-lease":
		out, err = adminStaleLease(args, time.Now())
	}
	if err != nil {
		return recoveryWorkerRefusal(err)
	}
	return json.Marshal(out)
}

// adminStaleLease previews or releases a lease whose holder is provably
// gone, under the owner's active Face ID window (BUG-20261020-20).
func adminStaleLease(args []string, now time.Time) (any, error) {
	lock, _, err := adminLegacyLeaseSession(args, now)
	if err != nil {
		return nil, err
	}
	defer lock.Close()
	s := projectlease.New("/var/lib/mcpshka/leases", policy.Default())
	switch args[0] {
	case "preview-stale-lease":
		return s.PreviewStaleRelease(args[3], now)
	case "force-revoke-lease":
		p, err := projectlease.DecodeForceResetPlan(args[3])
		if err != nil {
			return nil, err
		}
		return s.ForceRevoke(p, args[2], now)
	}
	p, err := projectlease.DecodeStaleReleasePlan(args[3])
	if err != nil {
		return nil, err
	}
	receipt, err := s.RevokeStaleByOwner(p, args[2], now)
	if err != nil {
		return nil, err
	}
	return projectlease.OwnerStaleReleaseResult{
		ReleaseResult: projectlease.ReleaseResult{ProjectRoot: p.Path, Released: true},
		Revocation:    receipt,
	}, nil
}
