package projectlease

import (
	"mcpshka/internal/policy"
	"mcpshka/internal/statestore"
	"os"
	"path/filepath"
	"testing"
)

func TestSQLiteLeaseSurvivesRestartAndRelease(t *testing.T) {
	root := t.TempDir()
	db, err := statestore.Open(filepath.Join(root, "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "state.mode"), []byte("sqlite-v1\n"), 0600)
	p := &policy.Policy{AllowedWorkdirs: []string{root}, DeniedCommands: map[string]struct{}{}}
	s := New(filepath.Join(root, "leases"), p)
	a, err := s.Acquire(root, "owner")
	if err != nil {
		t.Fatal(err)
	}
	s = New(filepath.Join(root, "leases"), p)
	if got, err := s.Status(root); err != nil || !got.Held {
		t.Fatal("lost lease", err)
	}
	if _, err := s.Acquire(root, "second"); err == nil {
		t.Fatal("duplicate writer")
	}
	if _, err := s.Release(root, "wrong"); err == nil {
		t.Fatal("wrong token")
	}
	if _, err := s.Release(root, a.Token); err != nil {
		t.Fatal(err)
	}
	if keys, err := db.List("leases/"); err != nil || len(keys) != 0 {
		t.Fatal("lease not removed", err)
	}
}
