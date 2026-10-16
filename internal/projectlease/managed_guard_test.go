package projectlease

import (
	"encoding/json"
	"mcpshka/internal/jobs"
	"path/filepath"
	"strings"
	"testing"
)

func TestInteractiveLeaseDoesNotAdmitTokenlessNativeJobs(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	holder, err := s.AcquireTracked(root, "interactive-owner", strings.Repeat("d", 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Guard(root, ""); err == nil {
		t.Fatal("unproven native writer admitted under interactive lease")
	}
	if _, err := s.ValidateHolder(root, holder.Token); err != nil {
		t.Fatal("guard invalidated legitimate holder token", err)
	}
	if _, err := s.Release(root, holder.Token); err != nil {
		t.Fatal(err)
	}
	if err := s.Guard(root, ""); err != nil {
		t.Fatal("released scope held", err)
	}
	m, err := jobs.New(filepath.Join(root, "jobs"), s.policy)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("e", 32)
	if _, err := s.AcquireManaged(root, id, m); err != nil {
		t.Fatal("owned release did not allow managed handoff", err)
	}
	if err := s.Guard(root, "workflow-"+id); err != nil {
		t.Fatal("exact managed owner rejected", err)
	}
	if err := s.Guard(root, ""); err == nil {
		t.Fatal("foreign tokenless caller admitted")
	}
	if err := s.Guard(root, "workflow-"+strings.Repeat("f", 32)); err == nil {
		t.Fatal("different execution admitted")
	}
}

func TestTrackedInteractiveHolderMutationIsTokenBound(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	first, err := s.AcquireTracked(root, "operator-a", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	runs := 0
	mutate := func() error { runs++; return nil }
	if err := s.WithInteractiveHolder(root, "", mutate); err == nil {
		t.Fatal("accepted missing token")
	}
	if err := s.WithInteractiveHolder(root, "wrong", mutate); err == nil {
		t.Fatal("accepted foreign token")
	}
	if runs != 0 {
		t.Fatal("foreign/missing owner executed effect")
	}
	if err := s.WithInteractiveHolder(root, first.Token, mutate); err != nil {
		t.Fatal(err)
	}
	if runs != 1 {
		t.Fatal("owner did not execute exactly once")
	}
	if err := s.Guard(root, ""); err == nil {
		t.Fatal("tokenless native job admitted")
	}
	if _, err := s.Release(root, first.Token); err != nil {
		t.Fatal(err)
	}
	second, err := s.AcquireTracked(root, "operator-b", strings.Repeat("b", 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WithInteractiveHolder(root, first.Token, mutate); err == nil {
		t.Fatal("stale token admitted")
	}
	if runs != 1 {
		t.Fatal("stale holder executed effect")
	}
	if err := s.WithInteractiveHolder(root, second.Token, mutate); err != nil {
		t.Fatal(err)
	}
	if runs != 2 {
		t.Fatal("new holder failed")
	}
}

func TestInteractiveHolderRefusesUntrackedOrManagedLease(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	legacy, err := s.Acquire(root, "legacy")
	if err != nil {
		t.Fatal(err)
	}
	called := false
	effect := func() error { called = true; return nil }
	if err := s.WithInteractiveHolder(root, legacy.Token, effect); err == nil {
		t.Fatal("legacy holder admitted")
	}
	if called {
		t.Fatal("legacy effect executed")
	}
	if _, err := s.Release(root, legacy.Token); err != nil {
		t.Fatal(err)
	}
	m, err := jobs.New(filepath.Join(root, "jobs"), s.policy)
	if err != nil {
		t.Fatal(err)
	}
	owned, err := s.AcquireManaged(root, strings.Repeat("c", 32), m)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WithInteractiveHolder(root, owned.Token, effect); err == nil {
		t.Fatal("managed token admitted as interactive")
	}
	if called {
		t.Fatal("managed effect executed")
	}
}

func TestManagedGuardRejectsMalformedOwnerIdentity(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	m, err := jobs.New(filepath.Join(root, "jobs"), s.policy)
	if err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("e", 32)
	if _, err := s.AcquireManaged(root, id, m); err != nil {
		t.Fatal(err)
	}
	r, err := s.readRecord(s.leasePath(root))
	if err != nil {
		t.Fatal(err)
	}
	r.Owner = "spoofed-display-owner"
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.database.Put("leases/"+filepath.Base(s.leasePath(root)), raw); err != nil {
		t.Fatal(err)
	}
	if err := s.Guard(root, "workflow-"+id); err == nil {
		t.Fatal("malformed display-owner binding admitted")
	}
}
