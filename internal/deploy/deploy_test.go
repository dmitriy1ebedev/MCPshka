package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mcpshka/internal/policy"
)

func writeVersionBinary(t *testing.T, path, version string) {
	t.Helper()
	body := "#!/bin/sh\nprintf 'mcpshka " + version + "\\n'\n"
	if err := os.WriteFile(path, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
}

func testService(t *testing.T, run commandRunner) (*Service, string, string, string) {
	t.Helper()
	base := t.TempDir()
	repo := filepath.Join(base, "mcpshka")
	binDir := filepath.Join(repo, "bin")
	helperDir := filepath.Join(repo, "packaging", "native")
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(helperDir, 0700); err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(helperDir, "self-deploy.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(base, "current-mcpshka")
	candidate := filepath.Join(binDir, "mcpshka-0.1.a.25.candidate")
	writeVersionBinary(t, current, "0.1.a.24")
	writeVersionBinary(t, candidate, "0.1.a.25")

	p := &policy.Policy{AllowedWorkdirs: []string{base}, DeniedCommands: map[string]struct{}{}}
	state := filepath.Join(base, "state", "deploys")
	if run == nil {
		run = func(context.Context, string, ...string) ([]byte, error) { return nil, nil }
	}
	return newService(p, state, repo, current, "/usr/bin/systemd-run", run), repo, candidate, state
}

func TestStartSchedulesPinnedSelfDeploy(t *testing.T) {
	var gotName string
	var gotArgs []string
	s, repo, candidate, _ := testService(t, func(_ context.Context, name string, args ...string) ([]byte, error) {
		gotName = name
		gotArgs = append([]string(nil), args...)
		return []byte("ok"), nil
	})

	out, err := s.Start(context.Background(), repo, candidate, "0.1.a.25")
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "accepted" || out.CurrentVersion != "0.1.a.24" || out.TargetVersion != "0.1.a.25" {
		t.Fatalf("unexpected result: %+v", out)
	}
	if gotName != "/usr/bin/systemd-run" {
		t.Fatalf("runner=%q", gotName)
	}
	joined := strings.Join(gotArgs, "\n")
	for _, want := range []string{
		"--collect", "--no-block", "--property=Type=oneshot",
		filepath.Join(repo, "packaging", "native", "self-deploy.sh"),
		candidate, "0.1.a.25", "0.1.a.24", out.StatusPath,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemd-run args missing %q: %q", want, gotArgs)
		}
	}
	status, err := s.Status(out.DeploymentID)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "accepted" || status.TargetVersion != "0.1.a.25" || status.CurrentVersion != "0.1.a.24" {
		t.Fatalf("unexpected status: %+v", status)
	}
}

func TestStartRejectsUnsafeCandidateAndVersionMismatch(t *testing.T) {
	s, repo, candidate, _ := testService(t, nil)

	if _, err := s.Start(context.Background(), repo, candidate, "0.1.a.26"); err == nil {
		t.Fatal("accepted version mismatch")
	}

	nestedDir := filepath.Join(repo, "bin", "nested")
	if err := os.MkdirAll(nestedDir, 0700); err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(nestedDir, "mcpshka-0.1.a.25.candidate")
	writeVersionBinary(t, nested, "0.1.a.25")
	if _, err := s.Start(context.Background(), repo, nested, "0.1.a.25"); err == nil {
		t.Fatal("accepted nested candidate")
	}

	other := filepath.Join(filepath.Dir(repo), "other")
	if err := os.MkdirAll(other, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(context.Background(), other, candidate, "0.1.a.25"); err == nil {
		t.Fatal("accepted unpinned project")
	}
}

func TestStartRunnerFailurePersistsFailedStatus(t *testing.T) {
	s, repo, candidate, stateDir := testService(t, func(context.Context, string, ...string) ([]byte, error) {
		return []byte("denied"), errors.New("runner failed")
	})
	_, err := s.Start(context.Background(), repo, candidate, "0.1.a.25")
	if err == nil || !strings.Contains(err.Error(), "runner failed") {
		t.Fatalf("unexpected error: %v", err)
	}
	entries, err := os.ReadDir(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("status files=%d want=1", len(entries))
	}
	id := strings.TrimSuffix(entries[0].Name(), ".json")
	status, err := s.Status(id)
	if err != nil {
		t.Fatal(err)
	}
	if status.State != "failed" {
		t.Fatalf("state=%q want failed", status.State)
	}
}

func TestStatusRejectsInvalidID(t *testing.T) {
	s, _, _, _ := testService(t, nil)
	for _, id := range []string{"", "../escape", "ABCDEF00"} {
		if _, err := s.Status(id); err == nil {
			t.Fatalf("accepted invalid id %q", id)
		}
	}
}
