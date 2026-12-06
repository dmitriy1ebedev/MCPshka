package jobs

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPipelineBuildCannotStandInForSealedTests(t *testing.T) {
	now := time.Now()
	m := &Manager{jobs: map[string]*Job{}}
	for _, stage := range []string{"test", "prepare", "build", "lint", "package", "verify"} {
		now = now.Add(time.Second)
		raw, _ := json.Marshal(map[string]string{"root": "/project", "commit": "head", "stage": stage})
		m.jobs[stage] = &Job{ID: stage, Workdir: "/project", State: Done, StartedAt: now, FinishedAt: now.Add(time.Minute), External: &ExternalBinding{Runtime: "fixture", Binding: raw}}
	}
	evidence, ok := m.SealedTestEvidence("/project", "head")
	if !ok || evidence.ID != "test" {
		t.Fatalf("non-test counted as test: %+v", evidence)
	}
	duration, ok := m.LastSealedSuccess("/project")
	if !ok || duration != time.Minute {
		t.Fatal(duration, ok)
	}
	delete(m.jobs, "test")
	if _, ok = m.SealedTestEvidence("/project", "head"); ok {
		t.Fatal("build proves phase test gate")
	}
	if _, ok = m.LastSealedSuccess("/project"); ok {
		t.Fatal("build used as passing test timeout")
	}
}

func TestSealedTestEvidenceUsesPinnedWorktreeScope(t *testing.T) {
	const worktree = "/root/repos/wt/project-feature"
	const repo = "/root/repos/project"
	now := time.Now()
	binding, _ := json.Marshal(map[string]string{"root": repo, "worktree": worktree, "commit": "tested"})
	m := &Manager{jobs: map[string]*Job{
		"job": {ID: "job", Workdir: worktree, State: Done, StartedAt: now, FinishedAt: now.Add(time.Second), External: &ExternalBinding{Runtime: "workbench", Binding: binding}},
	}}
	if e, ok := m.SealedTestEvidence(worktree, "tested"); !ok || e.ID != "job" {
		t.Fatalf("lost linked-source evidence: %+v %v", e, ok)
	}
	if _, ok := m.SealedTestEvidence(repo, "tested"); ok {
		t.Fatal("linked result accepted as canonical checkout evidence")
	}
	if _, ok := m.SealedTestEvidence(worktree, "other"); ok {
		t.Fatal("linked result accepted for another source revision")
	}
}

func TestSealedTestEvidenceIgnoresPartialWorkflow(t *testing.T) {
	const root = "/root/repos/project"
	now := time.Now()
	binding, _ := json.Marshal(map[string]string{"root": root, "commit": "head"})
	ext := func() *ExternalBinding { return &ExternalBinding{Runtime: "workbench", Binding: binding} }
	m := &Manager{jobs: map[string]*Job{
		"full":    {ID: "full", Workdir: root, State: Done, StartedAt: now, FinishedAt: now.Add(time.Second), External: ext(), Command: "./tests/run.sh"},
		"browser": {ID: "browser", Workdir: root, State: Done, StartedAt: now.Add(time.Minute), FinishedAt: now.Add(2 * time.Minute), External: ext(), Command: "mcpshka-project-workflow", Args: []string{"browser", "digest", "head"}},
	}}
	if e, ok := m.SealedTestEvidence(root, "head"); !ok || e.ID != "full" {
		t.Fatalf("later browser workflow replaced full evidence: %+v %v", e, ok)
	}
	delete(m.jobs, "full")
	if e, ok := m.SealedTestEvidence(root, "head"); ok {
		t.Fatalf("browser workflow accepted as sealed_test: %+v", e)
	}
	m.jobs["test"] = &Job{ID: "test", Workdir: root, State: Done, StartedAt: now, FinishedAt: now.Add(time.Second), External: ext(), Command: "mcpshka-project-workflow", Args: []string{"test", "digest", "head"}}
	if e, ok := m.SealedTestEvidence(root, "head"); !ok || e.ID != "test" {
		t.Fatalf("test workflow lost: %+v %v", e, ok)
	}
	if _, ok := m.SealedTestEvidence(root, "other"); ok {
		t.Fatal("changed HEAD kept evidence")
	}
}
