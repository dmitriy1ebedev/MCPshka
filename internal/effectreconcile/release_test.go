package effectreconcile

import (
	"context"
	"testing"

	"mcpshka/internal/gitprovider"
)

func TestReleaseProbeRequiresExactTagCommitAndContent(t *testing.T) {
	ctx := context.Background()
	target := Target{Kind: "provider-release", Provider: "github", Namespace: "owner", Name: "repo", Action: "publish_release", Tag: "v1.3.7", Commit: "pinned", ContentHash: "exact"}
	for _, tc := range []struct {
		state  string
		tag    string
		commit string
		hash   string
		proven bool
		absent bool
	}{
		{"PUBLISHED", target.Tag, target.Commit, target.ContentHash, true, false},
		{"PUBLISHED", target.Tag, "other", target.ContentHash, false, false},
		{"PUBLISHED", target.Tag, target.Commit, "other", false, false},
		{"PUBLISHED", "v1.3.6", target.Commit, target.ContentHash, false, false},
		{"TAG_ONLY", target.Tag, target.Commit, "", false, true},
		{"TAG_ONLY", target.Tag, "other", "", false, false},
		{"ABSENT", target.Tag, "", "", false, true},
	} {
		probe := ReleaseProbe(func(context.Context, string, string, string) (gitprovider.ReleaseInfo, error) {
			return gitprovider.ReleaseInfo{State: tc.state, Tag: tc.tag, Commit: tc.commit, ContentHash: tc.hash}, nil
		})
		got, err := probe(ctx, Intent{Target: target})
		if err != nil || (got.Output != nil) != tc.proven || got.Absent != tc.absent {
			t.Fatalf("unexpected reconciliation %+v => %+v %v", tc, got, err)
		}
	}
}
