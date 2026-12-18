package releaseapply

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"mcpshka/internal/upgrader"
)

const releaseApplyBin = "/root/repos/mcpshka/bin"

func HexSHA(raw []byte) string {
	s := sha256.Sum256(raw)
	return hex.EncodeToString(s[:])
}

// Stage writes the root-owned candidates and the exact plan digest for the installer.
func Stage(version, current, tree string, images map[string][]byte) (upgrader.Plan, string, error) {
	p := upgrader.Host
	if !upgrader.VersionRE.MatchString(version) || !upgrader.VersionRE.MatchString(current) ||
		len(images["controller"]) == 0 || len(images["broker"]) == 0 {
		return upgrader.Plan{}, "", upgrader.Hold("invalid paired release staging request")
	}
	// Heal plans written before the archive existed: the hardened root broker
	// reads status without /root (MCP-371). A copy failure must not block the
	// install; only an old receipt would stay unverified.
	_ = p.ArchivePlans(0)
	space := 512<<20 + int64(len(images["controller"])+len(images["broker"]))
	for _, dir := range []string{p.Root, p.Bin} {
		if err := upgrader.CheckReserve(dir, space); err != nil {
			return upgrader.Plan{}, "", err
		}
	}
	paths := map[string]string{}
	for kind, prefix := range map[string]string{"controller": "mcpshka-", "broker": "mcpshka-broker-"} {
		digest := HexSHA(images[kind])
		dst := filepath.Join(releaseApplyBin, prefix+version+"."+digest[:12]+".candidate")
		if existing, err := upgrader.Read(dst, 0, 128<<20); err != nil || HexSHA(existing) != digest {
			if err := WriteRootFile(dst, images[kind], 0o700); err != nil {
				return upgrader.Plan{}, "", err
			}
		}
		paths[kind] = dst
	}
	planPath := p.PlanFile(version)
	op := make([]byte, 16)
	if _, err := rand.Read(op); err != nil {
		return upgrader.Plan{}, "", err
	}
	operation := hex.EncodeToString(op)
	pl := upgrader.Plan{
		Schema: upgrader.NativePlanSchema, OperationID: operation, Version: version,
		CurrentVersion: current, SourceTree: tree,
		Controller: HexSHA(images["controller"]), Broker: HexSHA(images["broker"]),
		ControllerCandidate: paths["controller"], BrokerCandidate: paths["broker"],
	}
	for name, pin := range map[string]*string{p.Controller: &pl.CurrentController, p.Broker: &pl.CurrentBroker} {
		raw, err := upgrader.Read(name, 0, 128<<20)
		if err != nil {
			return upgrader.Plan{}, "", err
		}
		*pin = HexSHA(raw)
	}
	if raw, err := upgrader.Read(planPath, 0, 16384); err == nil {
		previous, err := p.ParsePlan(raw)
		if err != nil {
			return upgrader.Plan{}, "", err
		}
		if previous.Schema != upgrader.NativePlanSchema {
			return upgrader.Plan{}, "", upgrader.Hold("existing legacy plan is reserved for its rollback")
		}
		pl.OperationID = previous.OperationID
		if previous != pl {
			return upgrader.Plan{}, "", upgrader.Hold("existing native plan differs")
		}
		return pl, HexSHA(raw), nil
	} else if !os.IsNotExist(err) {
		return upgrader.Plan{}, "", err
	}
	raw, err := json.Marshal(pl)
	if err != nil {
		return upgrader.Plan{}, "", err
	}
	if _, err := p.ParsePlan(raw); err != nil {
		return upgrader.Plan{}, "", err
	}
	if err := writeRootFile(planPath, raw, 0o600, unix.RENAME_NOREPLACE); err != nil {
		return upgrader.Plan{}, "", err
	}
	return pl, HexSHA(raw), nil
}

func WriteRootFile(path string, data []byte, mode os.FileMode) error {
	return writeRootFile(path, data, mode, 0)
}

func writeRootFile(path string, data []byte, mode os.FileMode, flags uint) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".release-apply-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil || tmp.Chmod(mode) != nil || tmp.Sync() != nil || tmp.Close() != nil {
		tmp.Close()
		return fmt.Errorf("write %s", filepath.Base(path))
	}
	if err := unix.Renameat2(unix.AT_FDCWD, tmp.Name(), unix.AT_FDCWD, path, flags); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
