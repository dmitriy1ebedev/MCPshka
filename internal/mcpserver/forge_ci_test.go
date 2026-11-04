package mcpserver

import (
	"mcpshka/internal/forgeci"
	"strings"
	"testing"
	"time"
)

func TestForgeCIRerunRequiresKnownSiteCommitAndRetryKey(t *testing.T) {
	in := ForgeCIInput{Provider: "gitverse", Mode: "rerun", Commit: strings.Repeat("a", 40), IdempotencyKey: "retry"}
	args, _, err := forgeJobInput(in)
	if err != nil || len(args) != 4 || args[2] != "rerun" {
		t.Fatal(args, err)
	}
	for _, bad := range []ForgeCIInput{
		{Provider: "github", Mode: in.Mode, Commit: in.Commit, IdempotencyKey: in.IdempotencyKey},
		{Provider: in.Provider, Mode: in.Mode, Commit: "HEAD", IdempotencyKey: in.IdempotencyKey},
		{Provider: in.Provider, Mode: in.Mode, Commit: in.Commit},
	} {
		if _, _, err := forgeJobInput(bad); err == nil {
			t.Fatal("unsafe rerun admitted", bad)
		}
	}
}

func TestForgeCIPublishBudgetCoversNetworkRetries(t *testing.T) {
	for _, mode := range []string{"publish", "status", "plan", "mirror", "rerun"} {
		_, opts, err := forgeJobInput(ForgeCIInput{Provider: "gitverse", Mode: mode, Commit: strings.Repeat("a", 40), IdempotencyKey: "retry"})
		if err != nil {
			t.Fatal(err)
		}
		if mode == "publish" {
			if opts.Timeout <= forgeci.PublishTimeout {
				t.Fatal("job truncates retry budget", opts.Timeout)
			}
		} else if opts.Timeout != 120*time.Second {
			t.Fatal("unrelated job budget changed", mode, opts.Timeout)
		}
	}
}

func TestForgeCIUsesHolderTokenWithoutPassingItToSubprocess(t *testing.T) {
	for _, token := range []string{"", "current-holder-secret"} {
		for _, mode := range []string{"publish", "status", "plan", "mirror", "rerun"} {
			in := ForgeCIInput{Provider: "gitverse", Mode: mode, Commit: strings.Repeat("a", 40), IdempotencyKey: "retry", LeaseToken: token}
			args, opts, err := forgeJobInput(in)
			if err != nil {
				t.Fatal(err)
			}
			if opts.HolderToken != token {
				t.Fatal("holder identity was not forwarded to job admission")
			}
			if token != "" && strings.Contains(strings.Join(args, " "), token) {
				t.Fatal("holder secret exposed in subprocess arguments")
			}
		}
	}
}
