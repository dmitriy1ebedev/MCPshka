package statestore

import (
	"bufio"
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestCoprocessExchangeTimesOutWithFullInputPipe(t *testing.T) {
	cmd := exec.Command("/bin/sleep", "60")
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var diagnostic sqliteDiagnostic
	c := &coprocess{cmd: cmd, in: in, out: bufio.NewReader(out), stderr: &diagnostic}
	t.Cleanup(c.stop)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.exchange(ctx, strings.Repeat(" ", 1<<20)+"SELECT 1;")
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "SQLite state TIMEOUT") || c.cmd != nil {
			t.Fatalf("exchange should time out and discard the process: %v", err)
		}
	case <-time.After(3 * time.Second):
		_ = cmd.Process.Kill()
		<-done
		t.Fatal("SQLite write blocked beyond the exchange deadline")
	}
}

func TestSQLiteErrorsDoNotExposeDiagnostics(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"Runtime error near line 1: database is locked (5)\n", "SQLite state BUSY"},
		{"Error: unable to open database /private/path\n", "SQLite state IO: CLI exchange failed"},
	} {
		err := sqliteDiagnostic(tc.raw).failure(t.Context())
		if err.Error() != tc.want {
			t.Fatalf("got %v, want %s", err, tc.want)
		}
	}
}
