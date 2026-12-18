package executorabort

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommitStopsOnlyThatCommitsTests(t *testing.T) {
	proc, man := t.TempDir(), t.TempDir()
	ProcDir, ManifestDir = proc, man
	var got []string
	stop = func(_ context.Context, unit string) error { got = append(got, unit); return nil }
	c, other := strings.Repeat("a", 40), strings.Repeat("b", 40)
	worker := func(pid, permit, launch, commit, purpose string) {
		os.MkdirAll(filepath.Join(proc, pid), 0o755)
		os.WriteFile(filepath.Join(proc, pid, "cmdline"), []byte("/usr/local/libexec/mcpshka-broker\x00executor-worker\x00"+permit+"\x00"+launch+"\x00"), 0o644)
		os.WriteFile(filepath.Join(man, permit+".manifest.json"), []byte(`{"purpose":"`+purpose+`","source":{"commit":"`+commit+`"}}`), 0o644)
	}
	worker("10", strings.Repeat("1", 32), strings.Repeat("c", 32), c, "project-module-test-v1")
	worker("11", strings.Repeat("2", 32), strings.Repeat("d", 32), other, "project-module-test-v1")
	worker("12", strings.Repeat("3", 32), strings.Repeat("e", 32), c, "release-build-v1")
	units, err := Commit(context.Background(), c)
	if err != nil || len(units) != 1 || units[0] != "mcpshka-executor-"+strings.Repeat("c", 32)+".service" || len(got) != 1 {
		t.Fatal(units, got, err)
	}
	if _, err := Commit(context.Background(), "x"); err == nil {
		t.Fatal("bad commit accepted")
	}
}
