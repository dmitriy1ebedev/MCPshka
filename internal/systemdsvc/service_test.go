package systemdsvc

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestStatusParsesBoundedShow(t *testing.T) {
	var got []string
	s := newService(map[string]struct{}{"demo.service": {}}, nil, func(ctx context.Context, args ...string) ([]byte, error) {
		got = append([]string(nil), args...)
		return []byte("Id=demo.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\nMainPID=123\nNRestarts=2\nExecMainStatus=0\n"), nil
	})
	st, err := s.Status(context.Background(), "demo.service")
	if err != nil {
		t.Fatal(err)
	}
	if st.Service != "demo.service" || st.ActiveState != "active" || st.MainPID != 123 || st.NRestarts != 2 {
		t.Fatalf("unexpected status: %+v", st)
	}
	if !slices.Contains(got, "demo.service") || !slices.Contains(got, "show") {
		t.Fatalf("unexpected argv: %#v", got)
	}
}

func TestRestartRequiresSeparateAllowlist(t *testing.T) {
	calls := 0
	s := newService(
		map[string]struct{}{"demo.service": {}},
		map[string]struct{}{"demo.service": {}},
		func(ctx context.Context, args ...string) ([]byte, error) {
			calls++
			if len(args) > 0 && args[0] == "restart" {
				return nil, nil
			}
			return []byte("Id=demo.service\nLoadState=loaded\nActiveState=active\nSubState=running\n"), nil
		},
	)
	st, err := s.Restart(context.Background(), "demo.service")
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || st.ActiveState != "active" {
		t.Fatalf("calls=%d status=%+v", calls, st)
	}

	blocked := newService(map[string]struct{}{"demo.service": {}}, nil, func(context.Context, ...string) ([]byte, error) {
		return nil, errors.New("must not run")
	})
	if _, err := blocked.Restart(context.Background(), "demo.service"); err == nil {
		t.Fatal("restart without restart allowlist accepted")
	}
}

func TestSelfRestartAndInvalidNamesAreRejected(t *testing.T) {
	s := newService(
		map[string]struct{}{"mcpshka.service": {}},
		map[string]struct{}{"mcpshka.service": {}},
		func(context.Context, ...string) ([]byte, error) { return nil, nil },
	)
	if _, err := s.Restart(context.Background(), "mcpshka.service"); err == nil {
		t.Fatal("self restart accepted")
	}
	for _, name := range []string{"", "../ssh.service", "-x.service", "ssh.socket", "x service.service"} {
		if validServiceName(name) {
			t.Fatalf("invalid name accepted: %q", name)
		}
	}
}

func TestLogsAreAllowlistedAndBounded(t *testing.T) {
	var gotMax int
	var gotArgs []string
	journal := func(ctx context.Context, maxBytes int, args ...string) ([]byte, bool, error) {
		gotMax = maxBytes
		gotArgs = append([]string(nil), args...)
		return []byte("line1\nline2\n"), true, nil
	}
	s := newService(
		map[string]struct{}{"demo.service": {}},
		nil,
		func(context.Context, ...string) ([]byte, error) { return nil, nil },
		journal,
	)
	out, err := s.Logs(context.Background(), "demo.service", 48*time.Hour, 9999, 999999)
	if err != nil {
		t.Fatal(err)
	}
	if gotMax != MaxLogBytes || out.SinceSeconds != int64(MaxLogSince/time.Second) || len(out.Lines) != 2 || !out.Truncated {
		t.Fatalf("unexpected logs result: %+v max=%d", out, gotMax)
	}
	for _, want := range []string{"--unit=demo.service", "--lines=500"} {
		if !slices.Contains(gotArgs, want) {
			t.Fatalf("missing journal arg %q in %#v", want, gotArgs)
		}
	}
	if _, err := s.Logs(context.Background(), "blocked.service", time.Minute, 10, 1024); err == nil {
		t.Fatal("logs for non-allowlisted service accepted")
	}
}

func TestJournalReadSupportsCursorAndLimits(t *testing.T) {
	var gotMax int
	var gotArgs []string
	journal := func(ctx context.Context, maxBytes int, args ...string) ([]byte, bool, error) {
		gotMax = maxBytes
		gotArgs = append([]string(nil), args...)
		return []byte("2026-10-07T08:00:00+0300 one\n2026-10-07T08:00:01+0300 two\n-- cursor: s=abc;i=2;b=3;m=4;t=5;x=6\n"), true, nil
	}
	s := newService(
		map[string]struct{}{"demo.service": {}},
		nil,
		func(context.Context, ...string) ([]byte, error) { return nil, nil },
		journal,
	)

	out, err := s.JournalRead(context.Background(), "demo.service", 48*time.Hour, 9999, 999999, "")
	if err != nil {
		t.Fatal(err)
	}
	if gotMax != MaxLogBytes || out.SinceSeconds != int64(MaxLogSince/time.Second) || len(out.Lines) != 2 ||
		out.NextCursor != "s=abc;i=2;b=3;m=4;t=5;x=6" || !out.Truncated {
		t.Fatalf("unexpected journal result: %+v max=%d", out, gotMax)
	}
	for _, want := range []string{"--unit=demo.service", "--show-cursor", "--lines=500"} {
		if !slices.Contains(gotArgs, want) {
			t.Fatalf("missing journal arg %q in %#v", want, gotArgs)
		}
	}
	if !slices.ContainsFunc(gotArgs, func(v string) bool { return strings.HasPrefix(v, "--since=@") }) {
		t.Fatalf("missing since arg in %#v", gotArgs)
	}

	gotArgs = nil
	out, err = s.JournalRead(context.Background(), "demo.service", time.Minute, 10, 2048, "s=abc;i=2;b=3;m=4;t=5;x=6")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(gotArgs, "--after-cursor=s=abc;i=2;b=3;m=4;t=5;x=6") {
		t.Fatalf("missing after-cursor arg in %#v", gotArgs)
	}
	if _, err := s.JournalRead(context.Background(), "demo.service", time.Minute, 10, 2048, "bad\ncursor"); err == nil {
		t.Fatal("invalid cursor accepted")
	}
	if _, err := s.JournalRead(context.Background(), "blocked.service", time.Minute, 10, 2048, ""); err == nil {
		t.Fatal("journal for non-allowlisted service accepted")
	}
}

func TestEnvironmentListsAreValidated(t *testing.T) {
	t.Setenv("MCPSHKA_SYSTEMD_SERVICES", "alpha.service, ../bad.service")
	t.Setenv("MCPSHKA_SYSTEMD_RESTART_SERVICES", "beta.service,mcpshka.service")
	s := NewFromEnvironment()
	if _, ok := s.statusAllowed["alpha.service"]; !ok {
		t.Fatal("status allowlist missing environment service")
	}
	if _, ok := s.restartAllowed["beta.service"]; !ok {
		t.Fatal("restart allowlist missing environment service")
	}
	if _, ok := s.restartAllowed["mcpshka.service"]; ok {
		t.Fatal("self restart should be removed from restart allowlist")
	}
}
