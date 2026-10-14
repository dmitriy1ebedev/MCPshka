package statestore

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeleteWithJournalAtomicAndConflict(t *testing.T) {
	db, e := Open(filepath.Join(t.TempDir(), "state.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	old := []byte("pinned lease")
	if _, e = db.PutIfAbsent("leases/test", old); e != nil {
		t.Fatal(e)
	}
	ok, e := db.DeleteWithJournal("leases/test", []byte("wrong lease"), "project-yields/test", []byte("proof"))
	if e != nil || ok {
		t.Fatalf("stale pin changed state: %v %v", ok, e)
	}
	if _, e = db.Get("project-yields/test"); !os.IsNotExist(e) {
		t.Fatalf("failed CAS created proof: %v", e)
	}
	if _, e = db.PutIfAbsent("project-yields/conflict", []byte("different prior journal")); e != nil {
		t.Fatal(e)
	}
	ok, e = db.DeleteWithJournal("leases/test", old, "project-yields/conflict", []byte("proof"))
	if e != nil || ok {
		t.Fatalf("journal collision released holder: %v %v", ok, e)
	}
	if _, e = db.Get("leases/test"); e != nil {
		t.Fatal(e)
	}
	ok, e = db.DeleteWithJournal("leases/test", old, "project-yields/test", []byte("proof"))
	if e != nil || !ok {
		t.Fatalf("atomic release failed: %v %v", ok, e)
	}
	if _, e = db.Get("leases/test"); !os.IsNotExist(e) {
		t.Fatalf("lease survived successful proof: %v", e)
	}
	proof, e := db.Get("project-yields/test")
	if e != nil || string(proof) != "proof" {
		t.Fatalf("release has no durable proof: %s %v", proof, e)
	}
}
