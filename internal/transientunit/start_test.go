package transientunit

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"mcpshka/internal/brokerwire"
	"mcpshka/internal/failure"
)

const timeoutMessage = "Job for mcpshka-test.service failed because a timeout was exceeded.\n"

func TestLaunchRetriesOnceWithLoadAdjustedBudget(t *testing.T) {
	for _, multiplier := range []int{1, 2} {
		phase := func(d time.Duration) time.Duration { return d * time.Duration(multiplier) }
		var calls [][]string
		var stderr bytes.Buffer
		err := launch(context.Background(), []string{"--quiet", "--no-block", "--unit=mcpshka-test", "--property=Type=exec", "/usr/bin/true", "--quiet"}, phase,
			func(args []string) (string, error) {
				calls = append(calls, args)
				if len(calls) == 1 {
					return timeoutMessage, errors.New("exit status 1")
				}
				return "", nil
			}, func(unit string, piped bool) bool {
				return unit == "mcpshka-test.service" && !piped
			}, &stderr)
		if err != nil || len(calls) != 2 || stderr.Len() != 0 {
			t.Fatalf("stderr=%q calls=%v error=%v", stderr.String(), calls, err)
		}
		want := [][]string{
			{"--unit=mcpshka-test", "--property=Type=exec", "--property=TimeoutStartSec=5000ms", "/usr/bin/true", "--quiet"},
			{"--unit=mcpshka-test", "--property=Type=exec", "--property=TimeoutStartSec=15000ms", "/usr/bin/true", "--quiet"},
		}
		if multiplier == 2 {
			want[0][2], want[1][2] = "--property=TimeoutStartSec=10000ms", "--property=TimeoutStartSec=30000ms"
		}
		for i := range calls {
			if !slices.Equal(calls[i], want[i]) {
				t.Fatalf("call %d: got %v, want %v", i, calls[i], want[i])
			}
		}
	}
}

func TestLaunchReportsPreciseTimeoutAndNeverReplaysUnprovenEffects(t *testing.T) {
	for _, tc := range []struct {
		name         string
		execType     string
		diagnostic   string
		proven       bool
		wantAttempts int
		wantCode     string
	}{
		{"second timeout", "exec", timeoutMessage, true, 2, brokerwire.SystemdStartTimeout},
		{"active or not observable", "exec", "Failed to start transient service unit: start operation timed out\n", false, 1, brokerwire.SystemdStartTimeout},
		{"oneshot may have run", "oneshot", timeoutMessage, true, 1, brokerwire.SystemdStartTimeout},
		{"transport uncertain", "exec", "Failed to start transient service unit: Connection timed out\n", true, 1, ""},
		{"runtime failure", "exec", "exit status 9\n", true, 1, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := 0
			err := launch(context.Background(), []string{"--unit=mcpshka-test.service", "--property=Type=" + tc.execType, "/usr/bin/true"}, func(d time.Duration) time.Duration { return d },
				func([]string) (string, error) { attempts++; return tc.diagnostic, errors.New("exit status 1") },
				func(string, bool) bool { return tc.proven }, nil)
			code := ""
			if e := failure.Details(err); e != nil {
				code = e.Code
			}
			if err == nil || attempts != tc.wantAttempts || code != tc.wantCode {
				t.Fatalf("attempts=%d reason=%q err=%v", attempts, code, err)
			}
		})
	}
}

func TestFailedBeforeActiveRejectsRuntimeTimeout(t *testing.T) {
	const failed = "\nActiveState=failed\nResult=timeout\nActiveEnterTimestampMonotonic="
	if !failedBeforeActive(failed+"0\n") || failedBeforeActive(failed+"101000\n") || failedBeforeActive(failed) {
		t.Fatal("retry requires a timed-out failed unit that never reached active")
	}
}

func TestConfiguredStartCeiling(t *testing.T) {
	var got []string
	err := launch(context.Background(), []string{"--unit=mcpshka-test", "--property=Type=exec", "--property=TimeoutStartSec=10s", "/usr/bin/true"},
		func(d time.Duration) time.Duration { return 2 * d },
		func(args []string) (string, error) {
			for _, arg := range args {
				if strings.HasPrefix(arg, "--property=TimeoutStartSec=") {
					got = append(got, arg)
				}
			}
			if len(got) == 1 {
				return timeoutMessage, errors.New("exit status 1")
			}
			return "", nil
		}, func(string, bool) bool { return true }, nil)
	if err != nil || !slices.Equal(got, []string{"--property=TimeoutStartSec=10000ms", "--property=TimeoutStartSec=10000ms"}) {
		t.Fatalf("got %v, err=%v", got, err)
	}
}
