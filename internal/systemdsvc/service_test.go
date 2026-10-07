package systemdsvc

import (
	"context"
	"errors"
	"slices"
	"testing"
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
