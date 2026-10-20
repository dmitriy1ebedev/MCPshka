package statestore

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrefixRangeMatchesBytePrefixOnly(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"job", "jobs", "jobs/a", "jobs/b/c", "jobs0", "jobs.x", "jobsz/a", "jobs/я"} {
		if err := db.Put(key, []byte(key)); err != nil {
			t.Fatal(err)
		}
	}
	keys, err := db.List("jobs/")
	if err != nil || strings.Join(keys, ",") != "jobs/a,jobs/b/c,jobs/я" {
		t.Fatalf("keys=%v err=%v", keys, err)
	}
	if n, err := db.Count("jobs/"); err != nil || n != 3 {
		t.Fatalf("count=%d err=%v", n, err)
	}
	if n, err := db.Count(""); err != nil || n != 8 {
		t.Fatalf("all=%d err=%v", n, err)
	}
	if got := prefixWhere("a\xff\xff"); !strings.Contains(got, "path<"+text("b")) {
		t.Fatalf("upper bound %q", got)
	}
	if got := prefixWhere("\xff"); strings.Contains(got, "path<") {
		t.Fatalf("unbounded prefix %q", got)
	}
}

func TestScanPagesByBytesAndVisitsEveryRecordInOrder(t *testing.T) {
	db, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func(n int) { scanPageBytes = n }(scanPageBytes)
	scanPageBytes = 4096
	big := bytes.Repeat([]byte("x"), 3000)
	var want []string
	for i := 0; i < 300; i++ {
		key := fmt.Sprintf("jobs/%04d", i)
		payload := []byte(key)
		if i == 5 || i == 6 || i == 270 {
			payload = big
		}
		if err := db.Put(key, payload); err != nil {
			t.Fatal(err)
		}
		want = append(want, key)
	}
	if err := db.Put("jobsx", []byte("outside")); err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := db.Scan("jobs/", func(key string, payload []byte) error {
		if len(payload) != len(big) && string(payload) != key {
			return fmt.Errorf("payload mismatch for %s", key)
		}
		got = append(got, key)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("scan visited %d keys, want %d", len(got), len(want))
	}
}

func TestCoprocessesStayBoundedAcrossManyDatabases(t *testing.T) {
	if !coprocessEnabled() {
		t.Skip("coprocess disabled")
	}
	for i := 0; i < 3*maxCoprocesses; i++ {
		db, err := Open(filepath.Join(t.TempDir(), "state.db"))
		if err != nil {
			t.Fatal(err)
		}
		if err := db.Put("k", []byte("v")); err != nil {
			t.Fatal(err)
		}
	}
	live := 0
	coprocesses.Lock()
	for _, c := range coprocesses.byFile {
		if c.alive() {
			live++
		}
	}
	coprocesses.Unlock()
	if live > maxCoprocesses {
		t.Fatalf("%d live sqlite3 coprocesses, limit %d", live, maxCoprocesses)
	}
}

func TestRootProcessesNeverHoldACoprocess(t *testing.T) {
	if os.Geteuid() == 0 && coprocessEnabled() {
		t.Fatal("root must use one-shot SQLite so WAL side files never outlive an ownership change")
	}
}
