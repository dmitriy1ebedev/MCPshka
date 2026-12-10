package transientunit

import (
	"crypto/sha256"
	"encoding/hex"
)

// LeaseRecoveryArgs builds the fixed recovery worker sandbox from broker-validated arguments.
func LeaseRecoveryArgs(args []string, raw []byte, legacyDir, rescueDir string) (string, []string) {
	digest := sha256.Sum256(raw)
	unit := "mcpshka-lease-recovery-" + hex.EncodeToString(digest[:16])
	capabilities := "CAP_DAC_OVERRIDE CAP_SETUID CAP_SETGID CAP_SYS_PTRACE"
	switch args[0] {
	case "recover-legacy-lease":
		capabilities += " CAP_CHOWN CAP_FOWNER"
	case "preview-interactive-fence", "repair-interactive-fence", "preview-stale-lease", "release-stale-lease", "force-revoke-lease", "self-heal-stale-permits":
		capabilities += " CAP_CHOWN"
	}
	command := []string{"--unit=" + unit, "--collect", "--wait", "--pipe", "--quiet",
		"--property=Type=exec", "--property=User=root", "--property=Group=root", "--property=UMask=0077",
		"--property=RuntimeMaxSec=45s", "--property=MemoryMax=128M", "--property=CPUQuota=50%", "--property=TasksMax=16", "--property=KillMode=control-group",
		"--property=NoNewPrivileges=yes", "--property=PrivateTmp=yes", "--property=PrivateDevices=yes", "--property=PrivateNetwork=yes",
		"--property=ProtectSystem=strict", "--property=ProtectHome=tmpfs",
		// ProtectHome's /root is 0700: git dropped to the repo owner (mcpshka)
		// could not enter /root/repos, so every stale release failed with
		// "exact worktree is unavailable" (R7, 03.12). Empty /root, 0711.
		"--property=TemporaryFileSystem=/root:mode=0711",
		"--property=BindReadOnlyPaths=/root/repos",
		"--property=ReadWritePaths=/var/lib/mcpshka /var/lib/mcpshka-executor",
		"--property=CapabilityBoundingSet=" + capabilities,
		// statestore drops sqlite3 to the database owner. With NoNewPrivileges
		// and seccomp sandboxing PID1 otherwise denies that setresuid (EPERM),
		// leaving the worker without SQLite lease authority.
		"--property=AmbientCapabilities=CAP_SETUID CAP_SETGID",
		"--property=RestrictAddressFamilies=AF_UNIX", "--property=RestrictNamespaces=yes",
		"--property=ProtectKernelTunables=yes", "--property=ProtectKernelModules=yes", "--property=ProtectControlGroups=yes"}
	if legacyDir != "" {
		command = append(command, "--property=ReadWritePaths="+legacyDir)
	}
	if rescueDir != "" {
		command = append(command, "--property=BindPaths=-"+rescueDir, "--property=ReadWritePaths=-"+rescueDir)
	}
	command = append(command, "/usr/local/libexec/mcpshka-broker", "lease-recovery-worker")
	return unit, append(command, args...)
}
