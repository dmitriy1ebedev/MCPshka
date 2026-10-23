package mcpserver

import (
	"strings"
	"testing"
)

func TestForgeCIRerunRequiresGitVerseCommitAndRetryKey(t *testing.T) {
	in := ForgeCIInput{Provider: "gitverse", Mode: "rerun", Commit: strings.Repeat("a", 40), IdempotencyKey: "retry"}
	args, _, err := forgeJobInput(in)
	if err != nil || len(args) != 4 || args[2] != "rerun" {
		t.Fatal(args, err)
	}
	for _, bad := range []ForgeCIInput{
		{Provider: "moshub", Mode: in.Mode, Commit: in.Commit, IdempotencyKey: in.IdempotencyKey},
		{Provider: in.Provider, Mode: in.Mode, Commit: "HEAD", IdempotencyKey: in.IdempotencyKey},
		{Provider: in.Provider, Mode: in.Mode, Commit: in.Commit},
	} {
		if _, _, err := forgeJobInput(bad); err == nil {
			t.Fatal("unsafe rerun admitted", bad)
		}
	}
}
