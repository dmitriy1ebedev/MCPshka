package hostprocess

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseStatAndList(t *testing.T) {
	f := make([]string, 22)
	for i := range f {
		f[i] = "0"
	}
	f[0] = "S"
	f[1] = "7"
	f[11] = "100"
	f[12] = "100"
	f[19] = "1000"
	f[21] = "2"
	p, err := ParseStat("42 (name with ) parentheses) "+strings.Join(f, " "), 20)
	if err != nil || p.PID != 42 || p.PPID != 7 || p.CPU != 20 || p.RSS != 2*int64(os.Getpagesize()) {
		t.Fatal(p, err)
	}
	for _, raw := range []string{"", "1 (x) S", "1 (x) " + strings.Repeat("bad ", 22)} {
		if _, err := ParseStat(raw, 0); err == nil {
			t.Fatal("accepted bad stat", raw)
		}
	}
	if got := Cgroups("0::/system.slice/new.service/child\n"); len(got) != 1 || got[0] != "/system.slice/new.service/child" {
		t.Fatal(got)
	}
	if _, err = List("", "bad", 1); err == nil {
		t.Fatal("bad sort")
	}
}

func TestListProcMatchesPIDAndCommandTextBeforeLimit(t *testing.T) {
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("uptime", "20.0 0.0\n")
	for _, fixture := range []struct {
		pid int
		cmd string
	}{{31, "runner\x00--pending=42\x00"}, {42, "worker\x00"}} {
		dir := fmt.Sprint(fixture.pid)
		stat := make([]string, 22)
		for i := range stat {
			stat[i] = "0"
		}
		stat[0] = "S"
		write(filepath.Join(dir, "stat"), fmt.Sprintf("%d (proc) %s\n", fixture.pid, strings.Join(stat, " ")))
		write(filepath.Join(dir, "status"), fmt.Sprintf("Uid:\t%d\t0\t0\t0\n", os.Getuid()))
		write(filepath.Join(dir, "cgroup"), "0::/system.slice/fixture.service\n")
		write(filepath.Join(dir, "cmdline"), fixture.cmd)
	}
	out, err := listProc(root, "42", "pid", 2)
	if err != nil || len(out) != 2 || out[0].PID != 31 || out[1].PID != 42 {
		t.Fatalf("contains filter should match both PID and command: %v %v", out, err)
	}
	out, err = listProc(root, "42", "pid", 1)
	if err != nil || len(out) != 1 || out[0].PID != 31 {
		t.Fatalf("limit must follow PID sorting: %v %v", out, err)
	}
}
