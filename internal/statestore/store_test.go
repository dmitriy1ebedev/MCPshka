package statestore

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDurableAtomicRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	key := "idempotency/quote'and\nnewline.json"
	payload := []byte("private\x00payload")
	var winners atomic.Int32
	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			ok, err := db.PutIfAbsent(key, payload)
			if err != nil {
				t.Error(err)
			}
			if ok {
				winners.Add(1)
			}
		}()
	}
	workers.Wait()
	if winners.Load() != 1 {
		t.Fatalf("fresh inserts=%d", winners.Load())
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	got, err := db.Get(key)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("durability err=%v", err)
	}
	if ok, err := db.Replace(key, []byte("wrong"), []byte("next")); err != nil || ok {
		t.Fatalf("stale replace ok=%v err=%v", ok, err)
	}
	if ok, err := db.Replace(key, payload, []byte("next")); err != nil || !ok {
		t.Fatalf("replace ok=%v err=%v", ok, err)
	}
	if ok, err := db.Delete(key, payload); err != nil || ok {
		t.Fatalf("stale delete ok=%v err=%v", ok, err)
	}
	if ok, err := db.Delete(key, []byte("next")); err != nil || !ok {
		t.Fatalf("delete ok=%v err=%v", ok, err)
	}
	if _, err := db.Get(key); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing err=%v", err)
	}
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatalf("mode=%o", info.Mode().Perm())
	}
}

func TestCorruptionAndUnknownSchemaFailClosed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.PutIfAbsent("jobs/a/metadata.json", []byte("secret")); err != nil {
		t.Fatal(err)
	}
	if err := exec.Command("/usr/bin/sqlite3", path, "UPDATE records SET payload=x'00'").Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Get("jobs/a/metadata.json"); err == nil {
		t.Fatal("corrupt record accepted")
	}
	if err := exec.Command("/usr/bin/sqlite3", path, "PRAGMA user_version=99").Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil {
		t.Fatal("unknown schema accepted")
	}
}

func TestUnsafePathAndSnapshotSchemaTwo(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "state.db")
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"../escape", "/absolute", "a/../escape", "", "a//b"} {
		if _, err := db.PutIfAbsent(key, []byte("data")); err == nil {
			t.Fatalf("unsafe key accepted: %q", key)
		}
	}
	link := filepath.Join(root, "link.db")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(link); err == nil {
		t.Fatal("symlink database accepted")
	}
	if err := exec.Command("/usr/bin/sqlite3", path, "ALTER TABLE records ADD COLUMN size_bytes INTEGER NOT NULL DEFAULT 0; PRAGMA user_version=2").Run(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.PutIfAbsent("jobs/a/metadata.json", []byte("record")); err != nil {
		t.Fatal(err)
	}
	got, err := db.Get("jobs/a/metadata.json")
	if err != nil || string(got) != "record" {
		t.Fatalf("schema two err=%v", err)
	}
}

func TestUntrustedSchemaCannotBecomeFilesystemAuthority(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "state.db")
	if _, err := Open(file); err != nil {
		t.Fatal(err)
	}
	sql := "CREATE TRIGGER injected AFTER INSERT ON records BEGIN SELECT writefile('" + filepath.Join(root, "escaped") + "',x'00'); END;"
	if err := exec.Command("/usr/bin/sqlite3", file, sql).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(file); err == nil {
		t.Fatal("untrusted trigger accepted as state schema")
	}
	if _, err := os.Stat(filepath.Join(root, "escaped")); !os.IsNotExist(err) {
		t.Fatal("schema produced a filesystem side effect")
	}
}

func TestSafeConnectionRejectsTriggerAddedAfterOpen(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "state.db")
	db, err := Open(file)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "escaped")
	sql := "CREATE TRIGGER injected AFTER INSERT ON records BEGIN SELECT writefile('" + target + "',x'00'); END;"
	if err := exec.Command("/usr/bin/sqlite3", file, sql).Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := db.PutIfAbsent("jobs/a", []byte("data")); err == nil {
		t.Fatal("injected filesystem function executed")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("filesystem side effect")
	}
}
