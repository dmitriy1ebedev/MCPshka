package protectedgit

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPruneReceiptsKeepsLiveAndRecent(t *testing.T) {
	root := t.TempDir()
	write := func(rel, commit string, age time.Duration) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(commit+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
		at := time.Now().Add(-age)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
	}
	c := func(b byte) string { return strings.Repeat(string(b), 40) }
	write("refs/heads/main", c('a'), 0)
	write(ReceiptDir+"/live", c('a'), 30*24*time.Hour)  // names the head
	write(ReceiptDir+"/old1", c('b'), 10*24*time.Hour)  // stale
	write(ReceiptDir+"/old2", c('c'), 9*24*time.Hour)   // stale
	write(ReceiptDir+"/fresh", c('d'), time.Hour)       // too young
	write(ReceiptDir+"/newest", c('e'), 5*24*time.Hour) // kept by keep=2
	n, err := PruneReceipts(context.Background(), root, 2, 72*time.Hour)
	if err != nil || n != 2 {
		t.Fatalf("removed %d, %v; want 2", n, err)
	}
	left, _ := os.ReadDir(filepath.Join(root, ReceiptDir))
	var names []string
	for _, e := range left {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != "fresh,live,newest" {
		t.Fatalf("left %v", names)
	}
}

func TestPruneReceiptsWithoutHeadsRemovesNothing(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, ReceiptDir, "x")
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("b", 40)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if n, err := PruneReceipts(context.Background(), root, 0, 0); err == nil || n != 0 {
		t.Fatalf("pruned %d without heads (%v)", n, err)
	}
}
