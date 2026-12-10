package deploy

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"syscall"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/releaseprep"
	"mcpshka/internal/strictjson"
	"mcpshka/internal/upgrader"
)

const legacyAuthority = "/var/lib/mcpshka-release-gates"

var approvalID = regexp.MustCompile(`^[a-f0-9]{64}$`)

type sourceProof struct {
	Schema       string `json:"schema"`
	Deployment   string `json:"deployment_id"`
	SourceSHA    string `json:"source_sha"`
	Tree         string `json:"tree"`
	SourceDigest string `json:"source_digest"`
	Version      string `json:"version"`
	CIRun        int64  `json:"ci_run"`
	Controller   string `json:"controller_sha256"`
	Broker       string `json:"broker_sha256"`
	Receipt      string `json:"ci_receipt_sha256"`
	Operation    string `json:"operation_id,omitempty"`
}

func proofPath(id string) string {
	return filepath.Join(upgrader.Host.Root, "deployment-sources", id+".json")
}

func saveSourceProof(p sourceProof) error {
	path := proofPath(p.Deployment)
	dir := filepath.Dir(path)
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err := privateDir(dir); err != nil {
		return err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if err := errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	directory, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer directory.Close()
	return directory.Sync()
}

// ProductionProof reads native provenance or verifies a historical approval.
func ProductionProof(ctx context.Context, id string) ([]byte, error) {
	if !fenceDeploymentID.MatchString(id) {
		return nil, upgrader.Hold("invalid production deployment identity")
	}
	fd, err := syscall.Open(upgrader.Host.Lock, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if syscall.Fstat(fd, &st) != nil || st.Mode != syscall.S_IFREG|0600 || st.Uid != 0 || st.Nlink != 1 ||
		syscall.Flock(fd, syscall.LOCK_SH|syscall.LOCK_NB) != nil {
		return nil, upgrader.Hold("unsafe or busy deployment lock")
	}
	p, err := nativeProof(id)
	if os.IsNotExist(err) {
		p, err = historicalProof(id)
	}
	if err != nil {
		return nil, err
	}
	for path, pin := range map[string]string{upgrader.Host.Controller: p.Controller, upgrader.Host.Broker: p.Broker} {
		info, err := os.Lstat(path)
		if err != nil || info.Size() == 0 || info.Mode().Perm()&0o022 != 0 {
			return nil, upgrader.Hold("unsafe installed image")
		}
		hash, err := candidateimage.ProtectedImageHash(ctx, path, 0)
		if err != nil || hash != pin {
			return nil, upgrader.Hold("installed pair differs from deployment proof")
		}
	}
	p.Operation = ""
	return json.Marshal(p)
}

func nativeProof(id string) (sourceProof, error) {
	var p sourceProof
	path := proofPath(id)
	if err := privateDir(filepath.Dir(path)); err != nil {
		return p, err
	}
	raw, err := upgrader.Read(path, 0, 16384)
	if err != nil {
		return p, err
	}
	if json.Unmarshal(raw, &p) != nil || p.Deployment != id || p.Schema != "mcpshka.production-source/v1" {
		return p, upgrader.Hold("invalid native deployment proof")
	}
	u := upgrader.Upgrader{P: upgrader.Host}
	return p, u.VerifyCompleted(p.Operation)
}

func historicalProof(id string) (sourceProof, error) {
	if err := privateDir(legacyAuthority); err != nil {
		return sourceProof{}, err
	}
	dir, err := os.Open(legacyAuthority)
	if err != nil {
		return sourceProof{}, err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(129)
	if err != nil && err != io.EOF || len(names) > 128 {
		return sourceProof{}, upgrader.Hold("historical authority scan budget")
	}
	for _, name := range names {
		if !approvalID.MatchString(name) {
			continue
		}
		path := filepath.Join(legacyAuthority, name)
		if err := privateDir(path); err != nil {
			return sourceProof{}, err
		}
		consumed, err := upgrader.Read(filepath.Join(path, "consumed.json"), 0, 4096)
		if os.IsNotExist(err) {
			continue
		}
		var marker struct {
			ID         string `json:"deployment_id"`
			ConsumedAt int64  `json:"consumed_at"`
		}
		if err != nil || strictjson.DecodeUnique(consumed, &marker, 2) != nil {
			return sourceProof{}, upgrader.Hold("invalid historical consumption marker")
		}
		if marker.ID == id {
			return verifyApproval(id, path)
		}
	}
	return sourceProof{}, upgrader.Hold("sealed production deployment unavailable")
}

func verifyApproval(id, dir string) (sourceProof, error) {
	files := map[string][]byte{}
	for name, limit := range map[string]int64{"approval.json": 16384, "public.pem": 4096, "approval.sig": 4096, "ci-receipt.json": 16384} {
		raw, err := upgrader.Read(filepath.Join(dir, name), 0, limit)
		if err != nil {
			return sourceProof{}, err
		}
		files[name] = raw
	}
	block, rest := pem.Decode(files["public.pem"])
	if block == nil || len(rest) != 0 || block.Type != "PUBLIC KEY" {
		return sourceProof{}, upgrader.Hold("invalid historical public key")
	}
	key, err := x509.ParsePKIXPublicKey(block.Bytes)
	pub, ok := key.(ed25519.PublicKey)
	if err != nil || !ok || !ed25519.Verify(pub, files["approval.json"], files["approval.sig"]) {
		return sourceProof{}, upgrader.Hold("invalid historical release signature")
	}
	var approval struct {
		Schema     string          `json:"schema"`
		Digest     string          `json:"plan_sha256"`
		Plan       json.RawMessage `json:"plan"`
		ApprovedAt int64           `json:"approved_at"`
		ExpiresAt  int64           `json:"expires_at"`
	}
	if strictjson.DecodeUnique(files["approval.json"], &approval, 5) != nil || approval.Schema != "mcpshka.release-approval/v1" ||
		approval.Digest != filepath.Base(dir) {
		return sourceProof{}, upgrader.Hold("invalid historical release approval")
	}
	plan, err := releaseprep.ParsePlan(approval.Plan)
	if err != nil || plan.LegacyHelper == "" || plan.CanonicalDigest() != approval.Digest {
		return sourceProof{}, upgrader.Hold("invalid historical release plan binding")
	}
	source, _, err := plan.ValidateReceipt(files["ci-receipt.json"])
	if err != nil {
		return sourceProof{}, err
	}
	return newSourceProof(id, source, plan), nil
}
