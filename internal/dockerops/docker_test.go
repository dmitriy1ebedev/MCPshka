package dockerops

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestListIsBounded(t *testing.T) {
	run := func(ctx context.Context, maxBytes int, args ...string) ([]byte, bool, error) {
		if !slices.Contains(args, "ps") {
			t.Fatalf("unexpected args %#v", args)
		}
		var rows []byte
		for _, name := range []string{"a", "b", "c"} {
			line, _ := json.Marshal(map[string]string{
				"Names": name, "Image": "img", "State": "running", "Status": "Up",
			})
			rows = append(rows, line...)
			rows = append(rows, '\n')
		}
		return rows, false, nil
	}
	out, err := newService(nil, run).List(context.Background(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Containers) != 2 || !out.Truncated {
		t.Fatalf("unexpected list: %+v", out)
	}
}

func TestStatusParsesHealth(t *testing.T) {
	run := func(context.Context, int, ...string) ([]byte, bool, error) {
		return []byte(`{"Status":"running","Running":true,"Restarting":false,"OOMKilled":false,"Dead":false,"Pid":42,"ExitCode":0,"Health":{"Status":"healthy"}}`), false, nil
	}
	out, err := newService(nil, run).Status(context.Background(), "homeassistant")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Running || out.PID != 42 || out.HealthStatus != "healthy" {
		t.Fatalf("unexpected status: %+v", out)
	}
}

func TestLogsClampLimits(t *testing.T) {
	var gotMax int
	var gotArgs []string
	run := func(ctx context.Context, maxBytes int, args ...string) ([]byte, bool, error) {
		gotMax = maxBytes
		gotArgs = append([]string(nil), args...)
		return []byte("one\ntwo\n"), true, nil
	}
	out, err := newService(nil, run).Logs(context.Background(), "demo", 48*time.Hour, 9999, 999999)
	if err != nil {
		t.Fatal(err)
	}
	if gotMax != MaxLogBytes || out.SinceSeconds != int64(MaxLogSince/time.Second) || !out.Truncated {
		t.Fatalf("unexpected logs: %+v max=%d", out, gotMax)
	}
	for _, want := range []string{"logs", "--tail", "500", "demo"} {
		if !slices.Contains(gotArgs, want) {
			t.Fatalf("missing %q in %#v", want, gotArgs)
		}
	}
}

func TestRestartRequiresAllowlist(t *testing.T) {
	calls := 0
	run := func(ctx context.Context, maxBytes int, args ...string) ([]byte, bool, error) {
		calls++
		if len(args) > 0 && args[0] == "restart" {
			return []byte("demo\n"), false, nil
		}
		if len(args) > 0 && args[0] == "inspect" {
			return []byte(`{"Status":"running","Running":true}`), false, nil
		}
		return nil, false, errors.New("unexpected")
	}
	allowed := map[string]struct{}{"demo": {}}
	out, err := newService(allowed, run).Restart(context.Background(), "demo")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || !out.Running {
		t.Fatalf("calls=%d status=%+v", calls, out)
	}
	if _, err := newService(nil, run).Restart(context.Background(), "demo"); err == nil {
		t.Fatal("restart without allowlist accepted")
	}
}

func TestContainerNameValidation(t *testing.T) {
	for _, name := range []string{"homeassistant", "rootledger-app-1", "a.b_c"} {
		if !validContainerName(name) {
			t.Fatalf("valid name rejected %q", name)
		}
	}
	for _, name := range []string{"", "../x", "-bad", "name with space", "/x"} {
		if validContainerName(name) {
			t.Fatalf("invalid name accepted %q", name)
		}
	}
}
