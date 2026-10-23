package executor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"mcpshka/internal/failure"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSnapshotDeadlineHasReasonAndBudget(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	_, err := gitSnapshotReadEnv(ctx, t.TempDir(), nil, "cat-file", "-t", strings.Repeat("a", 40))
	e := failure.Details(err)
	if !errors.Is(err, ErrHold) || !errors.Is(err, context.DeadlineExceeded) || e == nil || e.Class != failure.Deadline || e.BudgetMillis == nil || e.Deadline == "" {
		t.Fatalf("BUG-81: %v", err)
	}
}
func TestMissingGitVerseWorkspaceSuggestsNextAttempt(t *testing.T) {
	for _, attempt := range []int{1, 4, 8} {
		t.Run(strconv.Itoa(attempt), func(t *testing.T) {
			repo, commit := "/root/repos/example", strings.Repeat("a", 40)
			seed := "integration-ci:gitverse:" + repo + ":" + commit
			if attempt > 1 {
				seed += ":attempt-" + strconv.Itoa(attempt)
			}
			sum := sha256.Sum256([]byte(seed))
			pin, _ := snapshotIdentity(CIEvidencePurpose, hex.EncodeToString(sum[:16]))
			m := Manifest{Pin: pin, Purpose: CIEvidencePurpose, Source: &SourceSnapshot{Repo: repo, Commit: commit}}
			base := filepath.Join(t.TempDir(), "removed-workspace")
			if err := os.Mkdir(base, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(base); err != nil {
				t.Fatal(err)
			}
			_, err := localGitVerseEvidence(m, base, commit, strings.Repeat("b", 40), uint32(os.Geteuid()))
			e := failure.Details(err)
			if !errors.Is(err, ErrHold) || !errors.Is(err, os.ErrNotExist) || e == nil || e.Class != failure.EvidenceMissing || e.Code != "EVIDENCE_WORKSPACE_MISSING" {
				t.Fatalf("BUG-82: %v", err)
			}
			a := e.NextSafeAction
			if a.Tool != "integration_test_prepare" || a.Arguments["path"] != repo || a.Arguments["commit"] != commit || a.Arguments["evidence"] != "gitverse" || a.Arguments["attempt"] != attempt+1 {
				t.Fatalf("wrong recovery: %+v", a)
			}
			if _, err := os.Stat(base); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("reader recreated workspace")
			}
		})
	}
}
func TestHoldPreservesTypedCause(t *testing.T) {
	cause := failure.NewHold(failure.EvidenceMissing, "MISSING", "inner", "evidence missing", nil)
	err := Hold(failure.FencedUnknown, "OUTER", "outer", "outer admission", cause)
	if err != cause || !errors.Is(err, ErrHold) {
		t.Fatalf("cause erased: %v", err)
	}
}
