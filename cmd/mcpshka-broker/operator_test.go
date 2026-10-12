package main

import (
	"os"
	"os/exec"
	"testing"
)

func TestProtectedRepositoryOperatorDeniesNonRoot(t *testing.T) {
	if os.Getenv("MCPSHKA_OPERATOR_TEST_CHILD") == "1" {
		os.Args = []string{"mcpshka-broker", "executor-prepare-repository", "0123456789abcdef0123456789abcdef"}
		main()
		os.Exit(0)
	}
	if os.Geteuid() == 0 {
		t.Skip("run in the native unprivileged test job")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestProtectedRepositoryOperatorDeniesNonRoot$")
	cmd.Env = append(os.Environ(), "MCPSHKA_OPERATOR_TEST_CHILD=1")
	out, err := cmd.CombinedOutput()
	exit, ok := err.(*exec.ExitError)
	if !ok || exit.ExitCode() != 2 || len(out) != 0 {
		t.Fatalf("operator did not deny before touching authority: exit=%v output=%q", err, out)
	}
}
