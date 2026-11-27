package executor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/failure"
)

type CandidateRetirement struct {
	Version            int
	State, Fingerprint string
	Candidate          CandidateOwnership
	Protected          [2]string
}

const CandidateDeploymentLock = candidateimage.CandidateDeploymentLock

// Fixed root-only maintenance boundary. No caller path or ownership claim is
// accepted; a fingerprint authorizes only this already-owned image.
func RetireCandidateImage(ctx context.Context, id, fingerprint string) (CandidateRetirement, error) {
	if os.Geteuid() != 0 || !idPattern.MatchString(id) {
		return CandidateRetirement{}, Hold(failure.PolicyDenied, "RETIRE_INPUT_INVALID", "candidate.RetireCandidateImage", "retirement requires root and candidate id", nil)
	}
	c, err := OpenAuthority()
	if err != nil {
		return CandidateRetirement{}, err
	}
	var result CandidateRetirement
	err = candidateimage.WithDeploymentLock(ctx, func() error {
		return withCandidateStoreLock(ctx, CandidateArtifactRoot, 0, func() error {
			raw, err := c.db.GetContext(ctx, candidateOwnershipKey(id))
			var born CandidateOwnership
			if err != nil || decodeCandidateRecord(raw, &born) != nil {
				return Hold(failure.FencedUnknown, "CANDIDATE_RECORD_UNAVAILABLE", "candidate.RetireCandidateImage", "candidate ownership record unavailable", err)
			}
			invoke := func() error {
				var err error
				result, err = c.retireCandidateLocked(ctx, CandidateArtifactRoot, id, fingerprint, [2]string{"/usr/local/bin/mcpshka", "/usr/local/bin/mcpshka.previous"}, 0, SystemdFence{})
				return err
			}
			root, err := os.OpenRoot(CandidateArtifactRoot)
			if err != nil {
				return Hold(failure.EvidenceMissing, "CANDIDATE_STORE_UNAVAILABLE", "candidate.RetireCandidateImage", "candidate store unavailable", err)
			}
			_, pathErr := root.Lstat(id + ".candidate")
			root.Close()
			if errors.Is(pathErr, os.ErrNotExist) {
				return invoke()
			}
			return c.WithPermitLock(ctx, born.Owner.Pin, invoke)
		})
	})
	return result, err
}

func candidateRetirementKey(id string) string {
	return "executor/candidate-retirements/v1/" + id + ".json"
}

func decodeCandidateRecord(raw []byte, out any) error {
	if len(raw) > 8192 {
		return Hold(failure.PolicyDenied, "CANDIDATE_RECORD_LIMIT", "candidate.decodeCandidateRecord", "candidate record too large", nil)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(out) != nil || d.Decode(new(any)) != io.EOF {
		return Hold(failure.FencedUnknown, "CANDIDATE_RECORD_INVALID", "candidate.decodeCandidateRecord", "candidate record invalid or has extra fields", nil)
	}
	return nil
}

func candidateRetirementFingerprint(p CandidateRetirement) string {
	p.State, p.Fingerprint = "", ""
	raw, _ := json.Marshal(p)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// The caller holds the deployment lock and store lock, in that order. Public
// entry points fix protected paths; worker-supplied hashes cannot protect files.
func (c *Controller) retireCandidateLocked(ctx context.Context, parent, id, fingerprint string, protected [2]string, uid uint32, observer stoppedObserver) (CandidateRetirement, error) {
	started := time.Now()
	if c.db == nil || !idPattern.MatchString(id) || fingerprint != "" && !digestPattern.MatchString(fingerprint) {
		return CandidateRetirement{}, Hold(failure.PolicyDenied, "RETIRE_PIN_INVALID", "candidate.retireCandidateLocked", "retirement database, id or fingerprint invalid", nil)
	}
	raw, err := c.db.GetContext(ctx, candidateOwnershipKey(id))
	var born CandidateOwnership
	if err != nil || decodeCandidateRecord(raw, &born) != nil || born.Version != 1 || born.ID != id || born.State != "READY" || born.Kind != "supervisor-copy-v1" || !digestPattern.MatchString(born.SHA256) || born.Parent.CommonDir != parent || born.Size != born.Artifact.Size || born.Artifact.Mode != 0400 || born.Artifact.UID != uid || born.Artifact.Links != 1 {
		return CandidateRetirement{}, Hold(failure.FencedUnknown, "CANDIDATE_OWNERSHIP_INVALID", "candidate.retireCandidateLocked", "candidate ownership binding invalid", err)
	}
	if err := revalidateCandidateParent(parent, born.Parent, born.ParentMount, uid); err != nil {
		return CandidateRetirement{}, err
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return CandidateRetirement{}, Hold(failure.EvidenceMissing, "CANDIDATE_PARENT_UNAVAILABLE", "candidate.retireCandidateLocked", "candidate parent unavailable", err)
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		return CandidateRetirement{}, Hold(failure.EvidenceMissing, "CANDIDATE_DIRECTORY_UNAVAILABLE", "candidate.retireCandidateLocked", "candidate directory unavailable", err)
	}
	defer dir.Close()
	key := candidateRetirementKey(id)
	prior, priorErr := c.db.GetContext(ctx, key)
	var saved CandidateRetirement
	if priorErr == nil {
		if decodeCandidateRecord(prior, &saved) != nil || saved.Version != 1 || saved.Candidate != born || !digestPattern.MatchString(saved.Fingerprint) || candidateRetirementFingerprint(saved) != saved.Fingerprint || saved.State != "DELETE_INTENT" && saved.State != "DELETED" {
			return CandidateRetirement{}, Hold(failure.FencedUnknown, "RETIRE_RECORD_INVALID", "candidate.retireCandidateLocked", "prior retirement receipt invalid", nil)
		}
	} else if !errors.Is(priorErr, os.ErrNotExist) {
		return CandidateRetirement{}, priorErr
	}
	_, pathErr := root.Lstat(id + ".candidate")
	if errors.Is(pathErr, os.ErrNotExist) && priorErr == nil {
		// Reconciling absence performs no deletion and needs no fresh owner or
		// currently installed image. The sealed operation is the recovery pin.
		if fingerprint == "" {
			return saved, nil
		}
		if fingerprint != saved.Fingerprint || dir.Sync() != nil {
			return saved, Hold(failure.FencedUnknown, "RETIRE_RECONCILE_FAILED", "candidate.retireCandidateLocked", "retirement fingerprint or directory sync unverified", nil)
		}
		return c.finishCandidateRetirement(key, prior, saved)
	}
	if pathErr != nil || priorErr == nil && saved.State == "DELETED" {
		return saved, Hold(failure.FencedUnknown, "CANDIDATE_PATH_CONFLICT", "candidate.retireCandidateLocked", "candidate path conflicts with prior deletion", pathErr)
	}
	if err := c.candidateOwnerStopped(ctx, born.Owner, observer); err != nil {
		return CandidateRetirement{}, err
	}
	plan := CandidateRetirement{Version: 1, State: "PLANNED", Candidate: born}
	for i, path := range protected {
		plan.Protected[i], err = candidateimage.ProtectedImageHash(ctx, path, uid)
		if err != nil {
			return CandidateRetirement{}, err
		}
		if plan.Protected[i] == born.SHA256 {
			return CandidateRetirement{}, Hold(failure.PolicyDenied, "PROTECTED_IMAGE_RETAINED", "candidate.retireCandidateLocked", "candidate is a protected installed image", nil)
		}
	}
	plan.Fingerprint = candidateRetirementFingerprint(plan)
	if priorErr == nil {
		if saved.Fingerprint != plan.Fingerprint {
			return plan, Hold(failure.FencedUnknown, "RETIRE_PLAN_CHANGED", "candidate.retireCandidateLocked", "retirement plan differs from saved intent", nil)
		}
	}
	if err := inspectCandidateOwnership(ctx, root, born, uid); err != nil {
		return plan, err
	}
	if fingerprint == "" {
		return plan, nil
	}
	if fingerprint != plan.Fingerprint {
		return plan, Hold(failure.FencedUnknown, "RETIRE_FINGERPRINT_MISMATCH", "candidate.retireCandidateLocked", "retirement fingerprint does not match plan", nil)
	}
	if priorErr != nil {
		plan.State = "DELETE_INTENT"
		prior, _ = json.Marshal(plan)
		ok, err := c.db.PutIfAbsent(key, prior)
		if err != nil || !ok {
			return plan, Hold(failure.FencedUnknown, "RETIRE_INTENT_CONFLICT", "candidate.retireCandidateLocked", "retirement intent could not be recorded", err)
		}
		saved = plan
	}
	// Private root-born storage excludes worker descriptors; the common store
	// lock excludes supervised publishers/readers until descriptor-relative unlink.
	if err := ctx.Err(); err != nil {
		return plan, contextFailure(ctx, "candidate.retireCandidateLocked", started, err)
	}
	if err := c.candidateOwnerStopped(ctx, born.Owner, observer); err != nil {
		return plan, err
	}
	if err := revalidateCandidateParent(parent, born.Parent, born.ParentMount, uid); err != nil {
		return plan, err
	}
	if err := inspectCandidateOwnership(ctx, root, born, uid); err != nil {
		return plan, err
	}
	if root.Remove(id+".candidate") != nil || dir.Sync() != nil {
		return plan, Hold(failure.FencedUnknown, "RETIRE_UNLINK_UNVERIFIED", "candidate.retireCandidateLocked", "candidate unlink or sync unverified", nil)
	}
	return c.finishCandidateRetirement(key, prior, saved)
}

func (c *Controller) finishCandidateRetirement(key string, raw []byte, saved CandidateRetirement) (CandidateRetirement, error) {
	if saved.State == "DELETED" {
		return saved, nil
	}
	saved.State = "DELETED"
	next, _ := json.Marshal(saved)
	ok, err := c.db.Replace(key, raw, next)
	if err != nil || !ok {
		return saved, Hold(failure.FencedUnknown, "RETIRE_COMMIT_CONFLICT", "candidate.finishCandidateRetirement", "retirement receipt could not be committed", err)
	}
	return saved, nil
}
