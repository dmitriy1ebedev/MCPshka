package effectreconcile

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"mcpshka/internal/gitprovider"
)

func TestProviderProbeRequiresExactRepo(t *testing.T) {
	for _, tc := range []struct {
		name                       string
		repo                       gitprovider.Repository
		err                        error
		found, absent, unavailable bool
	}{
		{name: "matching", repo: gitprovider.Repository{FullName: "owner/expected", Private: true}, found: true},
		{name: "wrong repository", repo: gitprovider.Repository{FullName: "owner/foreign", Private: true}},
		{name: "wrong visibility", repo: gitprovider.Repository{FullName: "owner/expected"}},
		{name: "not observed", err: &gitprovider.HTTPError{Status: http.StatusNotFound}, absent: true},
		{name: "unavailable", err: errors.New("provider timeout"), unavailable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := ProviderProbe(func(_ context.Context, owner, name string) (gitprovider.Repository, error) {
				if owner != "owner" || name != "expected" {
					t.Fatal("cross-repository probe", owner, name)
				}
				return tc.repo, tc.err
			})
			o, err := probe(t.Context(), Intent{Target: Target{Kind: "provider-create", Provider: "github", Namespace: "owner", Name: "expected", Private: true}})
			if (o.Output != nil) != tc.found || o.Absent != tc.absent || (err != nil) != tc.unavailable {
				t.Fatalf("observation=%+v err=%v", o, err)
			}
		})
	}
}

func TestHostRestartRequiresNewGeneration(t *testing.T) {
	for _, kind := range []string{"docker", "systemd"} {
		intent := Intent{Target: Target{Kind: kind, Name: "fixture", Action: "restart"}, Before: "old"}
		for _, tc := range []struct {
			running       bool
			generation    string
			found, absent bool
		}{
			{true, "new", true, false},
			{true, "old", false, true},
			{true, "", false, false},
			{false, "new", false, false},
		} {
			o := hostObservation(intent, tc.running, false, tc.generation, map[string]string{"id": "fixture"})
			if (o.Output != nil) != tc.found || o.Absent != tc.absent {
				t.Fatalf("%s input=%+v observation=%+v", kind, tc, o)
			}
		}
	}
}
