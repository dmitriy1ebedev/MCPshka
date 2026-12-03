package gitprovider

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"mcpshka/internal/distributedci"
)

func TestCanonicalShardPushRequiresPrivateDestination(t *testing.T) {
	for site, path := range map[Site]string{
		GitHub:      "/repos/dmitriy1ebedev/mcpshka-ci",
		GitVerse:    "/repos/dmitriy_1ebedev/mcpshka-ci",
		MosHub:      "/projects/lda6994%2Fmcpshka-ci",
		SourceCraft: "/repos/lda6994/mcpshka-ci",
	} {
		for _, visibility := range []string{`{"private":false}`, `{"visibility":"public","private":true}`, `{}`} {
			calls := 0
			c := testExtraForge(site, func(r *http.Request) string {
				calls++
				if r.Method != "GET" || r.URL.EscapedPath() != path {
					t.Errorf("checked wrong repo: %s", r.URL)
				}
				return visibility
			})
			p := CIProvider{Client: c, Repo: t.TempDir()}
			if err := p.publishRef(context.Background(), distributedci.Plan{}, "fixture"); err == nil || !strings.Contains(err.Error(), "repository_not_private") || calls != 1 {
				t.Fatal(site, visibility, err, calls)
			}
		}
	}
}
