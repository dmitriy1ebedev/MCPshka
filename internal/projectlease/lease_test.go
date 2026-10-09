package projectlease

import (
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"mcpshka/internal/policy"
	"mcpshka/internal/statestore"
)

func testService(t *testing.T, root string) *Service {
	t.Helper()
	p := &policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}}
	return New(filepath.Join(root, ".lease-state"), p)
}

func TestAdministrativeReviewDoesNotChangeWriter(t *testing.T) {
	root := t.TempDir()
	s := testService(t, root)
	held, err := s.AcquireTracked(root, "codex", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.ReviewAdministrativeTransfer(root)
	if err != nil {
		t.Fatal(err)
	}
	if before.Owner != "codex" || before.ExecutionID != held.Status.ExecutionID || !before.RequiresAdministrator || before.OwnerBound {
		t.Fatalf("unsafe review result: %+v", before)
	}
	after, err := s.Status(root)
	if err != nil {
		t.Fatal(err)
	}
	if !after.Held || after.Owner != "codex" || after.ExecutionID != held.Status.ExecutionID {
		t.Fatalf("review mutated writer: %+v", after)
	}
	if _, err := s.Release(root, held.Token); err != nil {
		t.Fatal(err)
	}
}

func TestAdministrativeTransferFencesOldOwner(t *testing.T) {
	root := t.TempDir()
	if _, err := statestore.Open(filepath.Join(root, "state.db")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "state.mode"), []byte("sqlite-v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s := testService(t, root)
	old, err := s.AcquireTracked(root, "codex", "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	proof := TransferProof{ExpectedOwner: "codex", ExpectedExecutionID: old.Status.ExecutionID, Authorized: true, JobsQuiescent: true, ProcessesQuiescent: true, DeploymentQuiescent: true, AuditRecorded: true}
	if _, err := s.TransferAdministrative(root, "chatgpt", TransferProof{ExpectedOwner: proof.ExpectedOwner, ExpectedExecutionID: proof.ExpectedExecutionID}); err == nil {
		t.Fatal("unverified administrative transfer accepted")
	}
	transferred, err := s.TransferAdministrative(root, "chatgpt", proof)
	if err != nil {
		t.Fatal(err)
	}
	if transferred.Status.Owner != "chatgpt" || transferred.Token == old.Token {
		t.Fatalf("invalid new holder: %+v", transferred.Status)
	}
	if _, err := s.Release(root, old.Token); err == nil {
		t.Fatal("old holder released replacement")
	}
	if _, err := s.HeartbeatRefresh(root, old.Token); err == nil {
		t.Fatal("old holder renewed replacement")
	}
	if _, err := s.TransferAdministrative(root, "third", proof); err == nil {
		t.Fatal("stale proof transferred replacement")
	}
	if _, err := s.Release(root, transferred.Token); err != nil {
		t.Fatal(err)
	}
}

func TestLeaseAcquireStatusRelease(t *testing.T) {
	root := t.TempDir()
	s := testService(t, root)

	got, err := s.Acquire(root, "chat-a")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Status.Held || got.Status.Owner != "chat-a" || got.Token == "" {
		t.Fatalf("unexpected acquire result: %+v", got)
	}
	status, err := s.Status(root)
	if err != nil {
		t.Fatal(err)
	}
	if !status.Held || status.Owner != "chat-a" {
		t.Fatalf("unexpected status: %+v", status)
	}
	if _, err := s.Release(root, "wrong-token"); err == nil {
		t.Fatal("wrong token released lease")
	}
	if _, err := s.Release(root, got.Token); err != nil {
		t.Fatal(err)
	}
	status, err = s.Status(root)
	if err != nil {
		t.Fatal(err)
	}
	if status.Held {
		t.Fatalf("lease still held: %+v", status)
	}
}

func TestLeaseCanonicalizesGitSubdirectory(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command("git", "init", "-q", root)
	cmd.Env = policy.MinimalEnv(root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	sub := filepath.Join(root, "internal", "x")
	if err := os.MkdirAll(sub, 0700); err != nil {
		t.Fatal(err)
	}
	s := testService(t, root)
	first, err := s.Acquire(sub, "chat-a")
	if err != nil {
		t.Fatal(err)
	}
	if first.Status.ProjectRoot != root {
		t.Fatalf("root=%q want %q", first.Status.ProjectRoot, root)
	}
	if _, err := s.Acquire(root, "chat-b"); err == nil {
		t.Fatal("same repository acquired through a second path")
	}
	if _, err := s.Release(root, first.Token); err != nil {
		t.Fatal(err)
	}
}

func TestLeaseIsAtomicAcrossServiceInstances(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, ".lease-state")
	p := &policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}}

	const contenders = 12
	var wg sync.WaitGroup
	results := make(chan AcquireResult, contenders)
	errs := make(chan error, contenders)
	for i := 0; i < contenders; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := New(dir, p).Acquire(root, "contender")
			if err != nil {
				errs <- err
				return
			}
			results <- got
		}()
	}
	wg.Wait()
	close(results)
	close(errs)

	var winners []AcquireResult
	for got := range results {
		winners = append(winners, got)
	}
	if len(winners) != 1 {
		t.Fatalf("winners=%d want 1", len(winners))
	}
	if len(errs) != contenders-1 {
		t.Fatalf("errors=%d want %d", len(errs), contenders-1)
	}
	if _, err := New(dir, p).Release(root, winners[0].Token); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyHeartbeatFailsClosedAndStatusNeverReclaims(t *testing.T) {
	root := t.TempDir()
	s := testService(t, root)
	held, err := s.Acquire(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Heartbeat(root, held.Token); err == nil {
		t.Fatal("legacy heartbeat must fail without cross-process CAS")
	}
	r := record{ProjectRoot: root, Owner: "owner", Token: held.Token, AcquiredAt: time.Now().UTC().Add(-time.Hour)}
	status := publicStatusAt(r, time.Now().UTC())
	if !status.Held || !status.ReconciliationRequired || status.Reclaimable || status.OwnerLiveness != "unverified" {
		t.Fatalf("old lease should require owner reconciliation, not takeover: %+v", status)
	}
	future := r
	future.AcquiredAt = time.Now().UTC().Add(10 * time.Minute)
	if got := publicStatusAt(future, time.Now().UTC()); !got.ReconciliationRequired || got.Reclaimable {
		t.Fatalf("future timestamp should fail closed: %+v", got)
	}
	if _, err := s.Release(root, held.Token); err != nil {
		t.Fatal(err)
	}
}

func TestValidateHolderRejectsReleasedAndReplacedReceipts(t *testing.T) {
	root := t.TempDir()
	s := testService(t, root)
	first, err := s.Acquire(root, "same-owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateHolder(root, first.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateHolder(root, "wrong"); err == nil {
		t.Fatal("accepted wrong token")
	}
	if _, err := s.Release(root, first.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateHolder(root, first.Token); err == nil {
		t.Fatal("accepted released receipt")
	}
	second, err := s.Acquire(root, "same-owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ValidateHolder(root, first.Token); err == nil {
		t.Fatal("accepted previous token for same owner")
	}
	if _, err := s.ValidateHolder(root, second.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Release(root, second.Token); err != nil {
		t.Fatal(err)
	}
}
