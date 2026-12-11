package jobs

import (
	"slices"
	"strings"
	"testing"
)

func TestBrowserScopeAdmissionFailsClosedInsteadOfSharingController(t *testing.T) {
	m := &Manager{}
	useScope, err := m.jobScope("/usr/local/bin/mcpshka", []string{"browser-run", "saved-spec.json"})
	if useScope || err == nil || !strings.Contains(err.Error(), "BROWSER_SCOPE_REQUIRED") {
		t.Fatalf("browser must not fall back to controller: scope=%v err=%v", useScope, err)
	}
	for _, cmd := range []struct {
		command string
		args    []string
	}{
		{"/usr/local/bin/mcpshka", []string{"version"}},
		{"/usr/bin/printf", []string{"browser-run"}},
		{"/usr/local/bin/mcpshka", nil},
	} {
		if useScope, err := m.jobScope(cmd.command, cmd.args); useScope || err != nil {
			t.Fatalf("ordinary jobs must retain current placement: scope=%v err=%v", useScope, err)
		}
	}
}

func TestBrowserOnlyScopeOptInDoesNotMoveOtherJobs(t *testing.T) {
	m := &Manager{browserScopeEnabled: true}
	if useScope, err := m.jobScope("mcpshka", []string{"browser-run", "saved-spec.json"}); !useScope || err != nil {
		t.Fatalf("browser-only isolation was not selected: scope=%v err=%v", useScope, err)
	}
	if useScope, err := m.jobScope("/usr/bin/printf", nil); useScope || err != nil {
		t.Fatalf("global scope mode changed: scope=%v err=%v", useScope, err)
	}
	m.scopeEnabled = true
	if useScope, err := m.jobScope("/usr/bin/printf", nil); !useScope || err != nil {
		t.Fatalf("existing global scope mode was not retained: scope=%v err=%v", useScope, err)
	}
}

func TestBrowserScopeHasBoundedSiblingBudgets(t *testing.T) {
	unit, cmd := buildBrowserScopedCommand("test", "/usr/local/bin/mcpshka", []string{"browser-run", "spec.json"}, 1<<30, 150, 512)
	if unit != "mcpshka-job-test.scope" {
		t.Fatalf("scope identity changed: %q", unit)
	}
	for _, required := range []string{"--scope", "--property=TasksMax=256", "--property=MemoryMax=1073741824", "--property=CPUQuota=150%"} {
		if !slices.Contains(cmd.Args, required) {
			t.Fatalf("missing browser bound %q in %v", required, cmd.Args)
		}
	}
	if slices.Contains(cmd.Args, "--slice=mcpshka.service") {
		t.Fatalf("browser shares the controller group: %v", cmd.Args)
	}
}
