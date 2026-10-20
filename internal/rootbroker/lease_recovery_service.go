package rootbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"mcpshka/internal/deploy"
	"mcpshka/internal/projectlease"
)

const legacyLeaseRepository = "/root/repos/mcpshka"

func validateLegacyLeaseRequest(args []string) error {
	if len(args) != 4 || !validHex(args[1], 32) || !safeOwner(args[2]) || args[2] == "local-stdio" {
		return errors.New("invalid fixed lease recovery identity")
	}
	switch args[0] {
	case "preview-legacy-lease", "status-legacy-lease":
		if args[3] != legacyLeaseRepository {
			return errors.New("fixed main repository required")
		}
	case "preview-interactive-fence":
		if !fenceRepairRepository(args[3]) {
			return errors.New("fixed fence repository required")
		}
	case "repair-interactive-fence":
		if _, err := decodeFenceRepairPlan(args[3]); err != nil {
			return err
		}
	case "recover-legacy-lease":
		if len(args[3]) > 8192 {
			return errors.New("lease recovery plan exceeds budget")
		}
		decoder := json.NewDecoder(bytes.NewReader([]byte(args[3])))
		decoder.DisallowUnknownFields()
		var p projectlease.RootSealedRecovery
		if decoder.Decode(&p) != nil || decoder.Decode(new(any)) != io.EOF || p.Path != legacyLeaseRepository || p.FenceRoot != legacyLeaseRepository || p.GitCommonDir != legacyLeaseRepository+"/.git" || p.Authorization != "" || p.LeaseID == "" || p.Owner == "" || !validHex(p.ExecutionID, 32) || !validHash(p.RecordSHA256) || !validHex(p.SnapshotTree, 40) || !validHash(p.JournalID) || p.NewOwner != "operator-root:mcpshka-one-tree-"+p.JournalID[:16] {
			return errors.New("invalid fixed main lease recovery plan")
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
	raw, err := json.Marshal(args)
	if err != nil {
		return "", nil, err
	}
	unit := "mcpshka-lease-recovery-" + shaHex(raw)[:32]
	repair := args[0] == "preview-interactive-fence" || args[0] == "repair-interactive-fence"
	bind := legacyLeaseRepository
	capabilities := "CAP_DAC_OVERRIDE CAP_SETUID CAP_SETGID CAP_SYS_PTRACE"
	if repair {
		// The fixed parent bind preserves evidence of child aliases. No project code runs here.
		bind = "/root/repos"
		capabilities += " CAP_CHOWN"
	}
	command := []string{"--unit=" + unit, "--collect", "--wait", "--pipe", "--quiet",
		"--property=Type=exec", "--property=User=root", "--property=Group=root", "--property=UMask=0077",
		"--property=RuntimeMaxSec=45s", "--property=MemoryMax=128M", "--property=CPUQuota=50%", "--property=TasksMax=16", "--property=KillMode=control-group",
		"--property=NoNewPrivileges=yes", "--property=PrivateTmp=yes", "--property=PrivateDevices=yes", "--property=PrivateNetwork=yes",
		"--property=ProtectSystem=strict", "--property=ProtectHome=tmpfs",
		"--property=BindReadOnlyPaths=" + bind,
		"--property=ReadWritePaths=/var/lib/mcpshka /var/lib/mcpshka-executor",
		"--property=CapabilityBoundingSet=" + capabilities,
		// statestore drops sqlite3 to the database owner. With NoNewPrivileges
		// and seccomp sandboxing PID1 otherwise denies that setresuid (EPERM),
		// leaving the worker without SQLite lease authority.
		"--property=AmbientCapabilities=CAP_SETUID CAP_SETGID",
		"--property=RestrictAddressFamilies=AF_UNIX", "--property=RestrictNamespaces=yes",
		"--property=ProtectKernelTunables=yes", "--property=ProtectKernelModules=yes", "--property=ProtectControlGroups=yes",
		"/usr/local/libexec/mcpshka-broker", "lease-recovery-worker"}
	return unit, append(command, args...), nil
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
	cmd := exec.CommandContext(ctx, "/usr/bin/systemd-run", command...)
	out := &limitedBuffer{limit: 65536}
	cmd.Stdout = out
	stderr := &limitedBuffer{limit: 4096}
	cmd.Stderr = stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("lease recovery worker outcome UNKNOWN; inspect unit %s and current holder; do not replay: %s", unit, stderr.Bytes())
	}
	if out.truncated || !json.Valid(out.Bytes()) {
		return nil, errors.New("invalid lease recovery worker result: UNKNOWN")
	}
	return out.Bytes(), nil
}

// The worker revalidates the live grant under the existing lock before any CAS.
func RunLegacyLeaseWorker(args []string) ([]byte, error) {
	if os.Geteuid() != 0 {
		return nil, errors.New("root lease recovery worker required")
	}
	if err := validateLegacyLeaseRequest(args); err != nil {
		return nil, err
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
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(out)
}
