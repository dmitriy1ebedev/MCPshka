package jobs

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestHeavyJobPriority(t *testing.T) {
	for _, tc := range []struct {
		command string
		args    []string
		opts    StartOptions
		want    bool
	}{
		{"go", []string{"test", "./..."}, StartOptions{}, true},
		{"/usr/local/bin/go", []string{"build", "./..."}, StartOptions{}, true},
		{"go", []string{"version"}, StartOptions{}, false},
		{"printf", nil, StartOptions{}, false},
		{"make", []string{"test"}, StartOptions{LowPriority: true}, true},
		{"go", []string{"test"}, StartOptions{DisableLowPriority: true}, false},
	} {
		if got := heavyJobPriority(tc.command, tc.args, tc.opts); got != tc.want {
			t.Errorf("priority %s %v = %v", tc.command, tc.args, got)
		}
	}
	command, args := lowPriorityCommand("go", []string{"test", "./x"})
	if command != "/usr/bin/ionice" || !reflect.DeepEqual(args, []string{"-c", "3", "/usr/bin/nice", "-n", "19", "--", "go", "test", "./x"}) {
		t.Fatalf("bad priority argv: %s %v", command, args)
	}
	_, cmd := buildScopedCommand("priority", command, args, DefaultMemoryLimit, DefaultCPUQuotaPercent, DefaultProcessLimit)
	if !reflect.DeepEqual(cmd.Args[len(cmd.Args)-len(args)-1:], append([]string{command}, args...)) {
		t.Fatalf("priority wrapper outside scope: %v", cmd.Args)
	}
}

func TestHeavyJobEffectivePriority(t *testing.T) {
	m, work := testManager(t)
	defer m.Close(time.Second)
	started, err := m.StartWithOptions("sleep", []string{"3"}, work, StartOptions{LowPriority: true})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		nice, err := exec.Command("ps", "-o", "ni=", "-p", strconv.Itoa(started.PID)).Output()
		if err != nil {
			t.Fatal(err)
		}
		io, err := exec.Command("/usr/bin/ionice", "-p", strconv.Itoa(started.PID)).Output()
		if err != nil {
			t.Fatal(err)
		}
		if strings.TrimSpace(string(nice)) == "19" && strings.TrimSpace(string(io)) == "idle" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("job did not acquire nice=19 and idle IO")
}

func TestHeavyJobPreservesExecutableResolution(t *testing.T) {
	m, work := testManager(t)
	defer m.Close(time.Second)
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\nprintf selected-toolchain"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	started, err := m.StartWithOptions("go", []string{"version"}, work, StartOptions{LowPriority: true})
	if err != nil {
		t.Fatal(err)
	}
	s := waitForTerminal(t, m, started.ID)
	out, err := m.Read(started.ID, "stdout", 0, 128)
	if err != nil || s.State != Done || out.Text != "selected-toolchain" {
		t.Fatalf("toolchain changed: %+v %+v %v", s, out, err)
	}
}
