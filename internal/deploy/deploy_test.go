package deploy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

func TestInstallBrokerSchedulesPinnedInstaller(t *testing.T) {
	var gotName string
	var gotArgs []string
	s, repo, _, _ := testService(t, func(_ context.Context, name string, args ...string) ([]byte, error) {
		gotName = name
		gotArgs = append([]string(nil), args...)
		return []byte("ok"), nil
	})

	helper := filepath.Join(repo, "packaging", "native", "install-broker.sh")
	if err := os.WriteFile(helper, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	broker := filepath.Join(repo, "bin", "mcpshka-broker")
	if err := os.WriteFile(broker, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	unitDir := filepath.Join(repo, "packaging", "systemd")
	if err := os.MkdirAll(unitDir, 0700); err != nil {
		t.Fatal(err)
	}
	unit := filepath.Join(unitDir, "mcpshka-broker.service")
	if err := os.WriteFile(unit, []byte("[Service]\nType=simple\n"), 0600); err != nil {
		t.Fatal(err)
	}

	out, err := s.InstallBroker(context.Background(), repo)
	if os.Geteuid() != 0 {
		if err == nil || !strings.Contains(err.Error(), "protected after service-user activation") {
			t.Fatalf("unprivileged broker bootstrap not rejected: %v", err)
		}
		if gotName != "" || out.State != "" {
			t.Fatal("denied bootstrap scheduled a privileged operation")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	if out.State != "accepted" || out.Root != repo || out.Helper != helper || out.Binary != broker {
		t.Fatalf("unexpected result: %+v", out)
	}
	if gotName != "/usr/bin/systemd-run" {
		t.Fatalf("runner=%q", gotName)
	}
	joined := strings.Join(gotArgs, "\n")
	for _, want := range []string{
		"--collect", "--no-block", "--property=Type=oneshot",
		"--property=TimeoutStartSec=90s", helper,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("systemd-run args missing %q: %q", want, gotArgs)
		}
	}
	for _, arg := range gotArgs {
		if strings.Contains(arg, "sh -c") || strings.Contains(arg, "sudo") {
			t.Fatalf("unsafe broker installer argument: %q", arg)
		}
	}
}

func TestCleanupCandidatesKeepsProductionAndRollback(t *testing.T) {
	s, repo, candidate, _ := testService(t, nil)
	writeVersionBinary(t, s.target+".previous", "0.1.a.23")
	binDir := filepath.Join(repo, "bin")
	keepCurrent := filepath.Join(binDir, "mcpshka-0.1.a.24.candidate")
	keepRollback := filepath.Join(binDir, "mcpshka-0.1.a.23.candidate")
	writeVersionBinary(t, keepCurrent, "0.1.a.24")
	writeVersionBinary(t, keepRollback, "0.1.a.23")
	stateDir := filepath.Join(binDir, "candidate-state-old")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "state.json"), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}

	plan, err := s.CleanupCandidates(context.Background(), repo, "")
	if err != nil {
		t.Fatal(err)
	}
	if plan.Applied || plan.Fingerprint == "" {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	for _, want := range []string{filepath.Base(candidate), "candidate-state-old"} {
		if !slices.Contains(plan.Remove, want) {
			t.Fatalf("remove plan missing %q: %+v", want, plan)
		}
	}
	for _, want := range []string{filepath.Base(keepCurrent), filepath.Base(keepRollback)} {
		if !slices.Contains(plan.Keep, want) {
			t.Fatalf("keep plan missing %q: %+v", want, plan)
		}
	}

	applied, err := s.CleanupCandidates(context.Background(), repo, plan.Fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if !applied.Applied {
		t.Fatalf("cleanup not applied: %+v", applied)
	}
	for _, path := range []string{candidate, stateDir} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("obsolete artifact still exists: %s err=%v", path, err)
		}
	}
	for _, path := range []string{keepCurrent, keepRollback} {
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("kept candidate missing: %s err=%v", path, err)
		}
	}
	if _, err := s.CleanupCandidates(context.Background(), repo, plan.Fingerprint); err == nil {
		t.Fatal("stale cleanup fingerprint accepted")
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

func TestCleanupCandidatesKeepsProductionAndRollbackVersionSuffixes(t *testing.T) {
	s, repo, _, _ := testService(t, nil)
	writeVersionBinary(t, s.target+".previous", "0.1.a.23")
	for _, version := range []string{"0.1.a.24", "0.1.a.23"} {
		for _, suffix := range []string{"-build", "-tests", "-20261012-arm64"} {
			name := "mcpshka-" + version + suffix + ".candidate"
			writeVersionBinary(t, filepath.Join(repo, "bin", name), version)
		}
	}
	plan, err := s.CleanupCandidates(context.Background(), repo, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"0.1.a.24", "0.1.a.23"} {
		for _, suffix := range []string{"-build", "-tests", "-20261012-arm64"} {
			name := "mcpshka-" + version + suffix + ".candidate"
			if !slices.Contains(plan.Keep, name) || slices.Contains(plan.Remove, name) {
				t.Fatalf("protected version suffix selected for removal: %s", name)
			}
		}
	}
}

func TestCandidateVersionMatchRequiresExactReleaseBoundary(t *testing.T) {
	for _, tc := range []struct {
		candidate, version string
		want               bool
	}{
		{"0.1.98", "0.1.98", true},
		{"0.1.98-build", "0.1.98", true},
		{"0.1.98-rc1-build", "0.1.98-rc1", true},
		{"0.1.980-build", "0.1.98", false},
		{"0.1.97-build", "0.1.98", false},
		{"-build", "", false},
	} {
		if got := candidateMatchesVersion(tc.candidate, tc.version); got != tc.want {
			t.Fatalf("candidate %q version %q: got %t want %t", tc.candidate, tc.version, got, tc.want)
		}
	}
}

// The new release numbering must deploy over a legacy alpha version without
// renaming or interpreting the previous binary's identity.
func TestStartAcceptsStageTierReleaseVersion(t *testing.T) {
	s, repo, candidate, _ := testService(t, nil)
	writeVersionBinary(t, candidate, "0.1.55")
	out, err := s.Start(context.Background(), repo, candidate, "0.1.55")
	if err != nil {
		t.Fatal(err)
	}
	if out.CurrentVersion != "0.1.a.24" || out.TargetVersion != "0.1.55" {
		t.Fatalf("unexpected identities: current=%q target=%q", out.CurrentVersion, out.TargetVersion)
	}
}
