package gitprovider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
)

func TestPublishReleaseChecksRefAndReconcilesLostResponse(t *testing.T) {
	sha := strings.Repeat("a", 40)
	next := strings.Repeat("b", 40)
	const tag = "v1.3.7"
	const base = "/repos/owner/venta"
	in := ReleaseInput{Tag: tag, Commit: sha, Title: "Venta 1.3.7", Notes: "RU / EN"}
	for _, tc := range []struct {
		name      string
		head      string
		initial   string
		postedSHA string
		lostReply bool
		wantPosts int
		wantState string
		wantErr   bool
	}{
		{"new", sha, "", sha, false, 1, "PUBLISHED", false},
		{"tag already correct", sha, sha, sha, false, 1, "PUBLISHED", false},
		{"wrong tag", sha, next, "", false, 0, "", true},
		{"wrong main", next, "", "", false, 0, "", true},
		{"lost response", sha, "", sha, true, 1, "PUBLISHED", false},
		{"wrong tag after post", sha, "", next, false, 1, "", true},
		{"post acknowledged without effect", sha, "", "", false, 1, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tagSHA, published, posts := tc.initial, false, 0
			var mu sync.Mutex
			c := testClient(t, GitHub, func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.Method == "GET" && r.URL.Path == base+"/git/ref/heads/main":
					fmt.Fprintf(w, `{"ref":"refs/heads/main","object":{"type":"commit","sha":%q}}`, tc.head)
				case r.Method == "GET" && r.URL.Path == base+"/git/ref/tags/"+tag && tagSHA != "":
					fmt.Fprintf(w, `{"ref":"refs/tags/%s","object":{"type":"commit","sha":%q}}`, tag, tagSHA)
				case r.Method == "GET" && r.URL.Path == base+"/releases/tags/"+tag && published:
					fmt.Fprintf(w, `{"id":18,"tag_name":%q,"name":%q,"body":%q}`, in.Tag, in.Title, in.Notes)
				case r.Method == "POST" && r.URL.Path == base+"/releases":
					posts++
					var body map[string]any
					if json.NewDecoder(r.Body).Decode(&body) != nil ||
						body["tag_name"] != tag || body["target_commitish"] != sha || body["draft"] != false ||
						body["prerelease"] != false || body["name"] != in.Title || body["body"] != in.Notes {
						t.Errorf("release payload was not pinned: %#v", body)
					}
					tagSHA, published = tc.postedSHA, tc.postedSHA != ""
					if tc.lostReply {
						w.WriteHeader(http.StatusBadGateway)
						return
					}
					w.WriteHeader(http.StatusCreated)
				case r.Method == "GET":
					http.NotFound(w, r)
				default:
					t.Errorf("unexpected provider mutation %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			})
			got, err := c.PublishRelease(context.Background(), "owner", "venta", in)
			mu.Lock()
			defer mu.Unlock()
			if (err != nil) != tc.wantErr || posts != tc.wantPosts || got.State != tc.wantState {
				t.Fatalf("got %+v, %v, %d POSTs", got, err, posts)
			}
			if tc.wantState == "PUBLISHED" && (got.Commit != sha || got.ContentHash != ReleaseContentHash(in.Title, in.Notes)) {
				t.Fatalf("unverified release: %+v", got)
			}
			if tc.wantErr && tc.wantPosts > 0 && !errors.Is(err, ErrUnknownEffect) {
				t.Fatalf("ambiguous response lost UNKNOWN: %v", err)
			}
		})
	}
}

func TestReleaseTagOnlyAndAnnotatedCommit(t *testing.T) {
	sha, annotated := strings.Repeat("a", 40), strings.Repeat("c", 40)
	c := testClient(t, GitHub, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/owner/venta/git/ref/tags/v1.3.7":
			fmt.Fprintf(w, `{"ref":"refs/tags/v1.3.7","object":{"type":"tag","sha":%q}}`, annotated)
		case "/repos/owner/venta/git/tags/" + annotated:
			fmt.Fprintf(w, `{"sha":%q,"object":{"type":"commit","sha":%q}}`, annotated, sha)
		default:
			http.NotFound(w, r)
		}
	})
	got, err := c.Release(context.Background(), "owner", "venta", "v1.3.7")
	if err != nil || got.State != "TAG_ONLY" || got.Commit != sha {
		t.Fatalf("annotated tag = %+v, %v", got, err)
	}
	for _, tag := range []string{"../heads/main", "v1.3", "v1.3.7%2fother", "v1.3.7-rc.1"} {
		if _, err := c.Release(context.Background(), "owner", "venta", tag); err == nil {
			t.Fatalf("accepted unsafe or unsupported tag %q", tag)
		}
	}
}

func TestPublishReleaseExactExistingReleaseNeverPosts(t *testing.T) {
	sha := strings.Repeat("a", 40)
	const publishedNotes = "RU / EN"
	in := ReleaseInput{Tag: "v1.3.7", Commit: sha, Title: "Venta 1.3.7", Notes: publishedNotes}
	c := testClient(t, GitHub, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("existing release must never be edited: %s", r.Method)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/heads/main"):
			fmt.Fprintf(w, `{"ref":"refs/heads/main","object":{"type":"commit","sha":%q}}`, sha)
		case strings.Contains(r.URL.Path, "/git/ref/tags/"):
			fmt.Fprintf(w, `{"ref":"refs/tags/%s","object":{"type":"commit","sha":%q}}`, in.Tag, sha)
		default:
			fmt.Fprintf(w, `{"id":18,"tag_name":%q,"name":%q,"body":%q}`, in.Tag, in.Title, publishedNotes)
		}
	})
	if got, err := c.PublishRelease(context.Background(), "owner", "venta", in); err != nil || got.State != "PUBLISHED" {
		t.Fatalf("idempotent observation failed: %+v %v", got, err)
	}
	in.Notes += " changed"
	if _, err := c.PublishRelease(context.Background(), "owner", "venta", in); err == nil {
		t.Fatal("attempt to replace notes should fail")
	}
}
