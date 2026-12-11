package jobs

import (
	"strings"
	"testing"
)

func TestFailuresKeepCompileErrorsAndFails(t *testing.T) {
	log := strings.Join([]string{
		"=== RUN   TestA",
		"# lane/cmd/lane-go",
		"cmd/lane-go/doh.go:42:7: undefined: dohAttempt",
		"--- FAIL: TestB (0.01s)",
		"    b_test.go:9: want 1 got 2",
		"FAIL\tlane/internal/x\t0.2s",
		"ok  \tlane/internal/y\t0.1s",
		"--- FAIL: TestB (0.01s)",
	}, "\n")
	got := TestFailures(log)
	want := []string{"# lane/cmd/lane-go", "cmd/lane-go/doh.go:42:7: undefined: dohAttempt", "--- FAIL: TestB (0.01s)", "FAIL\tlane/internal/x\t0.2s"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", got)
	}
}

func TestFailuresBounded(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 100; i++ {
		b.WriteString("--- FAIL: T" + strings.Repeat("x", i) + "\n")
	}
	got := TestFailures(b.String())
	if len(got) != maxFailureLines {
		t.Fatal(len(got))
	}
	for _, l := range got {
		if len(l) > maxFailureLen+len("…") {
			t.Fatal("line not cut")
		}
	}
}

func TestSlimDropsAccounting(t *testing.T) {
	code := 1
	s := Snapshot{ID: "j1", Command: "go", Args: []string{"test", "./..."}, PID: 42, MemoryLimitBytes: 1 << 30, ExitCode: &code, State: "exited"}
	got := s.Slim()
	if got.ID != "j1" || got.ExitCode == nil || got.PID != 0 || got.Args != nil || got.MemoryLimitBytes != 1<<30 {
		t.Fatalf("%+v", got)
	}
}
