package artifacts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

const (
	OwnerArtifactProvisionPath = "/etc/mcpshka/owner-artifacts.json"
	ownerArtifactState         = "/var/lib/mcpshka/owner-artifacts"
	ownerArtifactRun           = "/run/mcpshka/owner-artifacts"
	maxOwnerArtifactProvision  = 8192
)

type OwnerArtifactProvision struct {
	Origin               string                         `json:"origin"`
	Principal            string                         `json:"principal"`
	Audience             string                         `json:"audience"`
	StoreDir             string                         `json:"store_dir"`
	SocketDir            string                         `json:"socket_dir"`
	TailscaleVersion     string                         `json:"tailscale_version"`
	PrivateServeAttested bool                           `json:"private_serve_attested"`
	ApprovedImports      map[string]OwnerArtifactImport `json:"approved_imports,omitempty"`
}

var ownerTailscaleVersion = regexp.MustCompile("^[0-9]{1,3}\\.[0-9]{1,3}\\.[0-9]{1,3}$")

// ParseOwnerArtifactProvision validates the strict, operator-provisioned
// manifest format. A private route attestation is not a probe or an ACL
// change; its accuracy is the responsibility of the administrative recipe.
func ParseOwnerArtifactProvision(raw []byte) (OwnerArtifactProvision, error) {
	var c OwnerArtifactProvision
	if len(raw) == 0 || len(raw) > maxOwnerArtifactProvision {
		return c, errors.New("invalid owner artifact manifest size")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&c); err != nil {
		return c, errors.New("invalid owner artifact manifest")
	}
	var tail any
	if err := dec.Decode(&tail); !errors.Is(err, io.EOF) {
		return c, errors.New("unexpected owner artifact manifest data")
	}
	if c.StoreDir != ownerArtifactState || c.SocketDir != ownerArtifactRun || !validPublicationIdentity(c.Principal) || !validPublicationIdentity(c.Audience) || c.Principal == "local-stdio" || !c.PrivateServeAttested {
		return c, errors.New("owner artifact provisioning is incomplete")
	}
	if !ownerTailscaleVersion.MatchString(c.TailscaleVersion) {
		return c, errors.New("unverified Tailscale version for private artifact socket")
	}
	parts := strings.Split(c.TailscaleVersion, ".")
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	patch, _ := strconv.Atoi(parts[2])
	if major < 1 || (major == 1 && (minor < 104 || minor == 104 && patch < 4)) {
		return c, errors.New("Tailscale version lacks private socket security fixes")
	}
	if err := validateOwnerArtifactImports(c.ApprovedImports); err != nil {
		return OwnerArtifactProvision{}, err
	}
	if _, err := NewPublicationVerifier(c.Origin); err != nil {
		return c, err
	}
	return c, nil
}

// LoadOwnerArtifactProvision never creates a file, route or directory. Missing
// is disabled. Only the canonical, root-owned, non-writable configuration is
// accepted; callers may not choose an alternate path.
func LoadOwnerArtifactProvision() (OwnerArtifactProvision, bool, error) {
	return loadOwnerArtifactProvisionPinned("")
}

func loadOwnerArtifactProvisionPinned(expectedSHA string) (OwnerArtifactProvision, bool, error) {
	var c OwnerArtifactProvision
	parent := filepath.Dir(OwnerArtifactProvisionPath)
	real, err := filepath.EvalSymlinks(parent)
	if errors.Is(err, os.ErrNotExist) {
		return c, false, nil
	}
	if err != nil || real != parent {
		return c, false, errors.New("owner artifact config directory is not canonical")
	}
	// A service user must not be able to replace the approval manifest directory.
	pin, err := os.Lstat(parent)
	if err != nil || !pin.IsDir() || pin.Mode().Perm()&0022 != 0 {
		return c, false, errors.New("owner artifact config directory is not protected")
	}
	pinOwner, ok := pin.Sys().(*syscall.Stat_t)
	if !ok || pinOwner.Uid != 0 {
		return c, false, errors.New("owner artifact config directory must be root-owned")
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return c, false, err
	}
	defer root.Close()
	f, err := root.OpenFile(filepath.Base(OwnerArtifactProvisionPath), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return c, false, nil
	}
	if err != nil {
		return c, false, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > maxOwnerArtifactProvision {
		return c, false, errors.New("owner artifact config must be a protected regular file")
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok || owner.Uid != 0 {
		return c, false, errors.New("owner artifact config must be root-owned")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxOwnerArtifactProvision+1))
	if err != nil {
		return c, false, err
	}
	if expectedSHA != "" && serveSnapshotSHA(raw) != expectedSHA {
		return c, false, errors.New("owner artifact manifest changed after approval")
	}
	c, err = ParseOwnerArtifactProvision(raw)
	return c, err == nil, err
}
