package executor

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mcpshka/internal/cievidence"
)

// The CI evidence gate accepts GitHub's test run of the exact commit instead
// of rebuilding the module on the host. Root fetches and seals the evidence in
// a networked preparation unit; the offline worker re-verifies the sealed file
// and records the usual fenced result, so approval and the protected worker
// keep one evidence path for both kinds.
const (
	CIEvidencePurpose  = "project-ci-evidence-v1"
	CIEvidenceProfile  = "ci-evidence-v1"
	ciEvidencePackage  = "ci:github"
	ciEvidenceFile     = "evidence.json"
	ciEvidenceMaxBytes = 64 << 10
)

var ciEvidenceCommand = []string{"verify-ci-evidence", ciEvidenceFile}

func ciEvidenceCommandMatches(command []string) bool {
	return strings.Join(command, "\x00") == strings.Join(ciEvidenceCommand, "\x00")
}

// CIEvidenceIdentity names the permit for a bootstrap without preparing it.
func CIEvidenceIdentity(bootstrapID string) (Pin, string, error) {
	if !idPattern.MatchString(bootstrapID) {
		return Pin{}, "", ErrHold
	}
	p, launch := snapshotIdentity(CIEvidencePurpose, bootstrapID)
	return p, launch, nil
}

// PrepareCIEvidence seals evidence for commit after checking it against the
// commit's tree as read by the service user from the local repository.
func PrepareCIEvidence(ctx context.Context, bootstrapID, repo, commit string, ev cievidence.Evidence) (Manifest, error) {
	return prepareSealedTest(ctx, bootstrapID, repo, commit, ciEvidencePackage, CIEvidencePurpose, CIEvidenceProfile, append([]string(nil), ciEvidenceCommand...), 0, func(ctx context.Context) (func(string) (string, error), error) {
		tree, e := gitSnapshotRead(ctx, repo, "rev-parse", "--verify", commit+"^{tree}")
		if e != nil {
			return nil, ErrHold
		}
		if ev.Verify(commit, strings.TrimSpace(string(tree))) != nil {
			return nil, ErrHold
		}
		raw, e := json.Marshal(ev)
		if e != nil || len(raw) > ciEvidenceMaxBytes {
			return nil, ErrHold
		}
		return func(base string) (string, error) {
			f, e := os.OpenFile(filepath.Join(base, ciEvidenceFile), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0444)
			if e != nil {
				return "", e
			}
			_, e = f.Write(raw)
			if e == nil {
				e = f.Sync()
			}
			if ce := f.Close(); e == nil {
				e = ce
			}
			if e != nil {
				return "", e
			}
			return snapshotDigestLimited(base, 2, ciEvidenceMaxBytes)
		}, nil
	})
}

// runCIEvidence mirrors a sandboxed run without a child process: register the
// exact identity under the permit lock, verify the sealed evidence, record the
// result and stay visible until the broker drains and fences the unit.
func runCIEvidence(ctx context.Context, c *Controller, m Manifest, launchID string, identity Identity, path string) error {
	if e := c.WithPermitLock(ctx, m.Pin, func() error {
		if e := c.Register(ctx, m.Pin, launchID, identity); e != nil {
			return e
		}
		s, e := c.Inspect(ctx, m.Pin)
		if e != nil || s.State != "ACTIVE" {
			return ErrHold
		}
		return nil
	}); e != nil {
		return e
	}
	code, output := verifyCIEvidenceWorkspace(path, m.Source)
	result := ExecutionResult{Pin: m.Pin, LaunchID: launchID, Identity: identity, ExitCode: code, Output: output, ObservedAt: time.Now().UTC(), State: "EXITED_UNFENCED", Trust: "UNTRUSTED"}
	if e := persistWorkerExit(ctx, func(export context.Context) error {
		return c.WithPermitLock(export, m.Pin, func() error { return c.recordResult(export, result) })
	}); e != nil {
		return e
	}
	<-ctx.Done()
	return ctx.Err()
}

// verifyCIEvidenceWorkspace is the whole "test run" of a CI evidence permit:
// the sealed file (already digest-checked by the worker) must still prove an
// all-success run for the manifest's commit and the tree recorded with it.
func verifyCIEvidenceWorkspace(path string, source *SourceSnapshot) (int, string) {
	f, err := os.Open(filepath.Join(path, ciEvidenceFile))
	if err != nil {
		return 1, "CI evidence unreadable: HOLD"
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, ciEvidenceMaxBytes+1))
	if err != nil || len(raw) > ciEvidenceMaxBytes {
		return 1, "CI evidence exceeds budget: HOLD"
	}
	var ev cievidence.Evidence
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&ev) != nil || d.Decode(new(any)) != io.EOF {
		return 1, "CI evidence malformed: HOLD"
	}
	if err := ev.Verify(source.Commit, ev.Tree); err != nil {
		return 1, err.Error()
	}
	return 0, "GitHub CI passed for " + source.Commit + " (tree " + ev.Tree + ", base " + ev.BaseSHA + ")"
}
