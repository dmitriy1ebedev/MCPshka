package orchestration

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mcpshka/internal/agents"
	"mcpshka/internal/failure"
	"mcpshka/internal/roadmaprun"
)

func TestRoadmapWriteTargetUsesCheckoutLease(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "main")
	worktree := filepath.Join(root, "worktree")
	for _, dir := range []string{main, worktree} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	shared := filepath.Join(main, "ROADMAP.md")
	if err := os.WriteFile(shared, []byte("# Shared"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(worktree, ".git"), []byte("gitdir: ../main/.git/worktrees/test\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := roadmaprun.MainRoadmap(worktree); got != shared {
		t.Fatalf("shared roadmap read: %s", got)
	}
	_, err := roadmapWriteTarget(worktree)
	if detail := failure.Details(err); detail == nil || detail.Code != "ROADMAP_LEASE_SCOPE" || detail.NextSafeAction.Arguments["path"] != main {
		t.Fatalf("shared roadmap write must point to its owning checkout: %v", err)
	}
	local := filepath.Join(worktree, "ROADMAP.md")
	if err := os.Symlink(shared, local); err != nil {
		t.Fatal(err)
	}
	if _, err := roadmapWriteTarget(worktree); err == nil {
		t.Fatal("symlink must not authorize cross-checkout write")
	}
	if err := os.Remove(local); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte("# Local"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := roadmapWriteTarget(worktree); err != nil || got != local || roadmaprun.MainRoadmap(worktree) != local {
		t.Fatalf("local roadmap: %q, %v", got, err)
	}
}

func TestResumeReleasesOnlyProvenDeadTaskLease(t *testing.T) {
	old := resumeUnitsEnded
	defer func() { resumeUnitsEnded = old }()
	task := agents.Task{ID: "0123456789abcdef", Path: "/root/repos/demo", State: "failed", Lease: &agents.TaskLeaseCheckpoint{State: "unknown"}}
	for _, gone := range []bool{false, true} {
		lease := *task.Lease
		sample := task
		sample.Lease = &lease
		held, releases := true, 0
		resumeUnitsEnded = func(string) bool { return gone }
		d := AgentDeps{LeaseHeldBy: func(string, string) bool { return held }, ReleaseTaskLease: func(_ context.Context, session, owner string, got agents.Task) string {
			if session != "face-id" || owner != "owner" || got.ID != task.ID {
				t.Fatal(session, owner, got.ID)
			}
			releases++
			held = false
			return "released"
		}}
		err := recoverResumeLease(context.Background(), &sample, "face-id", "owner", d)
		if (err == nil) != gone || (releases == 1) != gone {
			t.Fatal(gone, releases, err)
		}
	}
	resumeUnitsEnded = func(string) bool { return true }
	d := AgentDeps{LeaseHeldBy: func(string, string) bool { return true }, ReleaseTaskLease: func(context.Context, string, string, agents.Task) string { return "kept: jobs active" }}
	if err := recoverResumeLease(context.Background(), &task, "face-id", "owner", d); err == nil {
		t.Fatal("successor started while lease remained held")
	}
	legacy := task
	legacy.Lease = nil
	if err := recoverResumeLease(context.Background(), &legacy, "face-id", "owner", d); err == nil {
		t.Fatal("legacy record hid a held lease")
	}
	task.State, task.ResumeAt = "retry_scheduled", time.Now().Add(time.Hour)
	d.LeaseHeldBy = func(string, string) bool { return false }
	if err := recoverResumeLease(context.Background(), &task, "face-id", "owner", d); err != nil {
		t.Fatal("dead runner timer blocked explicit resume", err)
	}
}
