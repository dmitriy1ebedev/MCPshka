package forge

import (
	"strings"
	"testing"
)

func TestProjectJobRunsInRequestedWorktree(t *testing.T) {
	commit := strings.Repeat("a", 40)
	base := ForgeCIInput{
		Provider:       "distributed",
		Mode:           "publish",
		Commit:         commit,
		IdempotencyKey: "worktree-scope",
		LeaseToken:     "worktree-holder",
		Path:           "/root/repos/diag",
	}

	args, _, workdir, err := Job(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(args) != 5 || args[4] != base.Path || workdir != base.Path {
		t.Fatalf("project job scope changed: %v %q", args, workdir)
	}

	// A project workdir must be validated against its own repository. The old
	// route discarded it and silently ran in the canonical main checkout.
	unverified := base
	unverified.Workdir = "/root/repos/wt/diag-unverified-worktree"
	if _, _, _, err := Job(unverified); err == nil {
		t.Fatal("unverified project workdir was discarded instead of rejected")
	}
}
