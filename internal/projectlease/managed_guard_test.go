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
