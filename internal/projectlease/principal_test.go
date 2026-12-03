package projectlease

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"
)

func TestImplicitPrincipalRenewsExistingLease(t *testing.T) {
	s, root := heartbeatSQLiteService(t)
	token, err := s.principalToken(root, "first")
	if err != nil || token == "" {
		t.Fatalf("acquire principal lease: %v", err)
	}
	current, err := s.readRecord(s.leasePath(root))
	if err != nil {
		t.Fatal(err)
	}
	current.HeartbeatAt = time.Now().Add(-5 * time.Minute).UTC()
	current.AcquiredAt = current.HeartbeatAt.Add(-time.Minute)
	body, err := json.Marshal(current)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.database.Put("leases/"+filepath.Base(s.leasePath(root)), body); err != nil {
		t.Fatal(err)
	}
	renewed, err := s.principalToken(root, "first")
	if err != nil || renewed != token {
		t.Fatalf("renew principal lease: %v", err)
	}
	status, err := s.Status(root)
	if err != nil || !status.HeartbeatAt.After(current.HeartbeatAt) || status.Generation != current.Generation {
		t.Fatalf("lease did not renew in place: %v", err)
	}
}
