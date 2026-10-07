package jobs

import (
	"slices"
	"testing"
)

func TestBuildScopedCommandUsesHardCgroupProperties(t *testing.T) {
	unit, cmd := buildScopedCommand("abc-1", "/usr/bin/printf", []string{"hello"}, 256*1024*1024, 150, 12)
	if unit != "mcpshka-job-abc-1.scope" {
		t.Fatalf("unit=%q", unit)
	}
	if cmd.Path != systemdRunPath {
		t.Fatalf("path=%q want=%q", cmd.Path, systemdRunPath)
	}
	for _, want := range []string{
		"--scope",
		"--wait",
		"--pipe",
		"--collect",
		"--unit=mcpshka-job-abc-1.scope",
		"--property=MemoryMax=268435456",
		"--property=CPUQuota=150%",
		"--property=TasksMax=64",
		"/usr/bin/printf",
		"hello",
	} {
		if !slices.Contains(cmd.Args, want) {
			t.Fatalf("missing arg %q in %#v", want, cmd.Args)
		}
	}
}

func TestScopeUnitValidation(t *testing.T) {
	for _, unit := range []string{
		"mcpshka-job-abc-1.scope",
		"mcpshka-job-123.scope",
	} {
		if !validScopeUnit(unit) {
			t.Fatalf("valid unit rejected: %q", unit)
		}
	}
	for _, unit := range []string{
		"",
		"ssh.service",
		"mcpshka-job-../../ssh.scope",
		"mcpshka-job-ABC.scope",
	} {
		if validScopeUnit(unit) {
			t.Fatalf("invalid unit accepted: %q", unit)
		}
	}
}

func TestCPUQuotaAndTasksAreClampedBeforeScope(t *testing.T) {
	m := &Manager{
		defaultCPUTimeLimit: MaxCPUTimeLimit,
		defaultMemoryLimit:  MaxMemoryLimit,
		defaultProcessLimit: DefaultProcessLimit,
	}
	_ = m
	unit, cmd := buildScopedCommand("cap", "/bin/true", nil, MaxMemoryLimit, MaxCPUQuotaPercent, MaxProcessLimit)
	if !validScopeUnit(unit) {
		t.Fatalf("bad unit: %q", unit)
	}
	if !slices.Contains(cmd.Args, "--property=CPUQuota=400%") {
		t.Fatalf("CPU quota missing: %#v", cmd.Args)
	}
	if !slices.Contains(cmd.Args, "--property=TasksMax=1024") {
		t.Fatalf("TasksMax missing: %#v", cmd.Args)
	}
}
