package artifacts

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type ownerServeRoundTripFunc func(*http.Request) (*http.Response, error)

func (f ownerServeRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestOwnerServeConditionalApply(t *testing.T) {
	const host = "appliance.example.ts.net:8448"
	const before = `{"Web":{"appliance.example.ts.net:8448":{"Handlers":{"/existing":{"Path":"/srv/existing"}}}}}`
	for _, test := range []struct {
		name, baselineSHA, etag, want string
		posts, postStatus             int
		apply                         bool
	}{
		{"success", serveSnapshotSHA([]byte(before)), "stable", "APPLIED", 1, 200, true},
		{"known baseline drift", "wrong", "stable", "HOLD", 0, 0, false},
		{"no wildcard revision", serveSnapshotSHA([]byte(before)), "*", "HOLD", 0, 0, false},
		{"concurrent write", serveSnapshotSHA([]byte(before)), "stable", "HOLD", 1, 412, false},
		{"unconfirmed write", serveSnapshotSHA([]byte(before)), "stable", "UNKNOWN", 1, 200, false},
		{"observed without success response", serveSnapshotSHA([]byte(before)), "stable", "OBSERVED", 1, 500, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			current := before
			posts := 0
			c := ownerServeCAS{http: &http.Client{Transport: ownerServeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != ownerServeAPI || req.Header.Get("Sec-Tailscale") != "localapi" {
					t.Fatalf("unexpected request %s", req.URL)
				}
				h := http.Header{}
				h.Set("ETag", test.etag)
				if req.Method == http.MethodGet {
					return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(current))}, nil
				}
				posts++
				if req.Method != http.MethodPost || req.Header.Get("If-Match") != test.etag || req.GetBody != nil {
					t.Fatal("Serve write lacks conditional revision or is replayable")
				}
				b, err := io.ReadAll(req.Body)
				if err != nil || VerifyOwnerServeRouteDelta([]byte(before), b, host) != nil {
					t.Fatal("write contains more than the owner mount")
				}
				if test.apply {
					current = string(b)
				}
				return &http.Response{StatusCode: test.postStatus, Header: h, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}}
			saved := false
			state, err := c.apply(context.Background(), host, test.baselineSHA, func(raw []byte) error {
				saved = string(raw) == before
				return nil
			})
			if saved != (test.posts > 0) {
				t.Fatal("baseline reservation did not match write admission")
			}
			if state != test.want || posts != test.posts {
				t.Fatalf("state=%s posts=%d err=%v", state, posts, err)
			}
		})
	}
}

func TestOwnerServeConditionalRollback(t *testing.T) {
	const host = "appliance.example.ts.net:8448"
	const before = `{"Web":{"appliance.example.ts.net:8448":{"Handlers":{"/existing":{"Path":"/srv/existing"}}}}}`
	configured, err := PlanOwnerServeRoute([]byte(before), host)
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, live, want string
		posts, response  int
	}{
		{"restored", string(configured), "APPLIED", 1, 200},
		{"already restored", before, "OBSERVED", 0, 0},
		{"unrelated drift", strings.Replace(string(configured), "/srv/existing", "/srv/other", 1), "HOLD", 0, 0},
		{"revision conflict", string(configured), "HOLD", 1, 412},
		{"not verified", string(configured), "UNKNOWN", 1, 500},
	} {
		t.Run(test.name, func(t *testing.T) {
			live, posts := test.live, 0
			c := ownerServeCAS{http: &http.Client{Transport: ownerServeRoundTripFunc(func(req *http.Request) (*http.Response, error) {
				h := http.Header{"Etag": []string{"stable"}}
				if req.Method == http.MethodGet {
					return &http.Response{StatusCode: 200, Header: h, Body: io.NopCloser(strings.NewReader(live))}, nil
				}
				posts++
				body, err := io.ReadAll(req.Body)
				if err != nil || string(body) != before || req.Header.Get("If-Match") != "stable" || req.GetBody != nil {
					t.Fatal("rollback is not pinned to the baseline and live revision")
				}
				if test.response == 200 {
					live = string(body)
				}
				return &http.Response{StatusCode: test.response, Body: io.NopCloser(strings.NewReader(""))}, nil
			})}}
			state, err := c.rollback(context.Background(), host, []byte(before))
			if state != test.want || posts != test.posts {
				t.Fatalf("state=%s posts=%d err=%v", state, posts, err)
			}
		})
	}
}
