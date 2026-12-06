package gitobjects

import (
	"strings"
	"sync"
	"testing"
)

func TestCacheSurvivesRestart(t *testing.T) {
	UseCacheDir(t.TempDir())
	defer UseCacheDir("")
	root := "/store/" + t.Name()
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	saveCache(root, []string{a, "junk", b})
	var done sync.Map
	loadCache(root, &done)
	for _, oid := range []string{a, b} {
		if _, ok := done.Load(oid); !ok {
			t.Fatalf("%s not restored", oid)
		}
	}
	if _, ok := done.Load("junk"); ok {
		t.Fatal("invalid id restored")
	}
}

func TestCacheDisabledWithoutDir(t *testing.T) {
	UseCacheDir("")
	saveCache("/x", []string{strings.Repeat("c", 40)})
	var done sync.Map
	loadCache("/x", &done)
	n := 0
	done.Range(func(any, any) bool { n++; return true })
	if n != 0 {
		t.Fatalf("restored %d without a cache dir", n)
	}
}
