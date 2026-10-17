package deploy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/brokerclient"
)

const deploymentFences = "/var/lib/mcpshka-deploy-fences"

var (
	fenceDeploymentID = regexp.MustCompile(`^[0-9]{13}-[a-f0-9]{12}$`)
	fenceSessionID    = regexp.MustCompile(`^[a-f0-9]{32}$`)
)

type deploymentFence struct {
	AuthorizationSessionID string `json:"authorization_session_id"`
	Schema                 string `json:"schema"`
	DeploymentID           string `json:"deployment_id"`
	ReceiptSHA256          string `json:"receipt_sha256"`
	FencedAt               int64  `json:"fenced_at"`
	Reason                 string `json:"reason"`
	GateSHA256             string `json:"gate_sha256"`
	HelperSHA256           string `json:"helper_sha256"`
	ObservedCurrentSHA256  string `json:"observed_current_sha256"`
}

func digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

func rootEvidence(path string, limit int64) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	before, err := f.Stat()
	if err != nil {
		return nil, err
	}
	pin, err := candidateMetadata(path, before)
	if err != nil || !before.Mode().IsRegular() || pin.UID != 0 || pin.Links != 1 || before.Mode().Perm()&0022 != 0 || before.Size() <= 0 || before.Size() > limit {
		return nil, errors.New("unsafe deployment fence evidence: HOLD")
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	after, err := f.Stat()
	if err != nil {
		return nil, err
	}
	final, err := candidateMetadata(path, after)
	named, statErr := os.Lstat(path)
	if err != nil || final != pin || int64(len(raw)) != before.Size() || statErr != nil || !os.SameFile(after, named) {
		return nil, errors.New("deployment fence evidence changed: HOLD")
	}
	return raw, nil
}

func validateFence(raw []byte, id, receiptHash, gateHash, helperHash string, now time.Time) error {
	if len(raw) > 8192 {
		return errors.New("deployment fence budget: HOLD")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	token, err := dec.Token()
	if err != nil || token != json.Delim('{') {
		return errors.New("invalid deployment fence: HOLD")
	}
	seen := map[string]bool{}
	for dec.More() {
		key, err := dec.Token()
		name, ok := key.(string)
		if err != nil || !ok || seen[name] {
			return errors.New("duplicate deployment fence field: HOLD")
		}
		seen[name] = true
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return err
		}
	}
	if _, err = dec.Token(); err != nil {
		return err
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return errors.New("trailing deployment fence data: HOLD")
	}
	dec = json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f deploymentFence
	if err := dec.Decode(&f); err != nil {
		return err
	}
	if len(seen) != 9 || f.Schema != "mcpshka.deployment-fence/v1" || f.DeploymentID != id || !fenceDeploymentID.MatchString(id) || f.ReceiptSHA256 != receiptHash || f.GateSHA256 != gateHash || f.HelperSHA256 != helperHash || !fenceSessionID.MatchString(f.AuthorizationSessionID) || f.FencedAt <= 0 || f.FencedAt > now.Unix() || strings.TrimSpace(f.Reason) == "" || len(f.Reason) > 200 {
		return errors.New("deployment fence pin mismatch: HOLD")
	}
	for _, hash := range []string{f.ReceiptSHA256, f.GateSHA256, f.HelperSHA256, f.ObservedCurrentSHA256} {
		if len(hash) != 64 {
			return errors.New("invalid deployment fence digest: HOLD")
		}
		decoded, err := hex.DecodeString(hash)
		if err != nil || hex.EncodeToString(decoded) != hash {
			return errors.New("invalid deployment fence digest: HOLD")
		}
	}
	for _, c := range f.Reason {
		if c < 32 {
			return errors.New("invalid deployment fence reason: HOLD")
		}
	}
	return nil
}

func observeStoredStatus(s Status, raw []byte, now time.Time) (Status, error) {
	s, err := observeStatus(s, now)
	if err != nil || terminal(s.State) {
		return s, err
	}
	info, err := os.Lstat(deploymentFences)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	real, err := filepath.EvalSymlinks(deploymentFences)
	if err != nil || real != deploymentFences || !info.IsDir() || !ok || st.Uid != 0 || info.Mode().Perm() != 0755 {
		return s, errors.New("unsafe deployment fence directory: HOLD")
	}
	fence, err := rootEvidence(filepath.Join(deploymentFences, s.DeploymentID+".json"), 8192)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	gate, err := rootEvidence(InstalledSelfDeploy, 131072)
	if err != nil {
		return s, err
	}
	helper, err := rootEvidence("/usr/local/libexec/mcpshka-self-deploy-guarded", 131072)
	if err != nil {
		return s, err
	}
	return withVerifiedFence(s, raw, fence, gate, helper, now)
}

// The exact 0.1.134 root upgrade preserved a previous gate and helper in a
// protected success journal. Ask the privileged broker to authenticate those
// historical root images instead of treating a legitimate upgrade as a revoked
// fence. No assertion from the unprivileged daemon or the receipt can do this.
func verifyRootHistoricalFence(s Status, raw, fence []byte) error {
	if s.DeploymentID != "1792159092900-1e327387d562" || !brokerclient.Enabled() {
		return errors.New("historical root attestation unavailable: HOLD")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	proof, err := brokerclient.Run(ctx, "historical-fence", s.DeploymentID, digest(raw), digest(fence))
	if err != nil {
		return fmt.Errorf("historical root attestation failed: HOLD: %w", err)
	}
	return verifyHistoricalProof(proof, s.DeploymentID, digest(raw), digest(fence))
}

func verifyHistoricalProof(raw []byte, id, receiptHash, fenceHash string) error {
	if len(raw) == 0 || len(raw) > 2048 {
		return errors.New("historical attestation size: HOLD")
	}
	var result struct {
		Schema        string `json:"schema"`
		State         string `json:"state"`
		DeploymentID  string `json:"deployment_id"`
		ReceiptSHA256 string `json:"receipt_sha256"`
		FenceSHA256   string `json:"fence_sha256"`
		UpgradeID     string `json:"upgrade_id"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&result); err != nil {
		return fmt.Errorf("invalid historical root attestation: %w", err)
	}
	var extra any
	if dec.Decode(&extra) != io.EOF ||
		result.Schema != "mcpshka.historical-fence-proof/v1" ||
		result.State != "VERIFIED_NONREPLAYABLE" ||
		result.DeploymentID != id || id != "1792159092900-1e327387d562" ||
		result.ReceiptSHA256 != receiptHash ||
		result.FenceSHA256 != fenceHash ||
		result.UpgradeID != "b738d46dd7322e50e3768769fcd360a9" {
		return errors.New("historical root attestation identity mismatch: HOLD")
	}
	return nil
}

func withVerifiedFence(s Status, raw, fence, gate, helper []byte, now time.Time) (Status, error) {
	if err := validateFence(fence, s.DeploymentID, digest(raw), digest(gate), digest(helper), now); err != nil {
		if historicalErr := verifyRootHistoricalFence(s, raw, fence); historicalErr != nil {
			return s, fmt.Errorf("deployment fence: %w; %v", err, historicalErr)
		}
	}
	s.Blocking = false
	s.Fenced = true
	s.FenceSHA256 = digest(fence)
	s.ReconciliationRequired = true
	s.ReasonCode = "FENCED_HISTORICAL_OUTCOME_UNKNOWN"
	s.NextAction = "retain_original_receipt_and_fence_never_replay"
	return s, nil
}
