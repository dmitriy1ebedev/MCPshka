package artifacts

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestOwnerDeliveryDoesNotIssueUnverifiedLinks(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := OpenPublicationStore(dir, scope(1024))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v, err := NewPublicationVerifier("https://node.tail.ts.net:8448")
	if err != nil {
		t.Fatal(err)
	}
	reads := 0
	accepted := false
	served := false
	guarded := false
	source := fixture("notes.txt", "hello", &reads)
	open := source.Open
	source.Open = func() (io.ReadCloser, error) {
		if !guarded {
			t.Fatal("read outside authority")
		}
		return open()
	}
	authorize := func(ctx context.Context, in PublishSelection, run func(PublicationGrant) error) error {
		if !accepted {
			return errors.New("owner approval required")
		}
		guarded = true
		defer func() { guarded = false }()
		return run(PublicationGrant{Principal: "owner", TailnetAudience: "audience", Files: []PublicationInput{source}})
	}
	service, err := NewOwnerDelivery(s, v, authorize)
	if err != nil {
		t.Fatal(err)
	}
	handler := s.DownloadHandler(func(*http.Request) (string, bool) { return "audience", true })
	v.client.Transport = publicationRoundTrip(func(r *http.Request) (*http.Response, error) {
		if guarded {
			t.Fatal("network probe under project guard")
		}
		w := httptest.NewRecorder()
		if !served {
			w.WriteHeader(404)
		} else {
			handler.ServeHTTP(w, r)
		}
		return w.Result(), nil
	})
	req := PublishSelection{Repository: "/root/repos/test", Commit: strings.Repeat("a", 40), Artifacts: []string{"dist/notes.txt"}, AdminSession: "face", LeaseToken: "lease", Key: "exact-1", TTLSeconds: 120}
	if _, err := service.Publish(context.Background(), req); err == nil || reads != 0 {
		t.Fatal("unauthorized source access")
	}
	before, err := service.Status(context.Background(), "owner", "", req.Key, false)
	if err != nil || before.Status != "NOT_FOUND" || len(before.Downloads) != 0 {
		t.Fatalf("bad original absence: %+v %v", before, err)
	}
	accepted = true
	hold, err := service.Publish(context.Background(), req)
	if err != nil || hold.Status != "STAGED" || hold.HTTPCheck != "FAILED" || len(hold.Downloads) != 0 || reads != 1 {
		t.Fatalf("unverified result %+v %v", hold, err)
	}
	served = true
	done, err := service.Publish(context.Background(), req)
	if err != nil || done.OperationID != hold.OperationID || done.Status != "PUBLISHED" || done.HTTPCheck != "PASS" || len(done.Downloads) != 1 || reads != 1 {
		t.Fatalf("replayed mutation or invalid proof %+v %v", done, err)
	}
	if _, err := s.Status("different", done.OperationID); !errors.Is(err, ErrPublicationNotFound) {
		t.Fatalf("scope: %v", err)
	}
	drift := req
	drift.Commit = strings.Repeat("b", 40)
	if _, err := service.Publish(context.Background(), drift); !errors.Is(err, ErrPublicationConflict) || reads != 1 {
		t.Fatalf("changed source reused receipt: %v", err)
	}
	if err := s.Revoke("owner", done.OperationID); err != nil {
		t.Fatal(err)
	}
	status, err := service.Status(context.Background(), "owner", "", req.Key, true)
	if err != nil || status.Status != "REVOKED" || len(status.Downloads) != 0 {
		t.Fatalf("replayed URL after revoke: %+v %v", status, err)
	}
	req.Artifacts = []string{"../not-permitted"}
	if _, err := service.Publish(context.Background(), req); err == nil {
		t.Fatal("relative traversal accepted")
	}
}

// A stream may already be open when the owner revokes the grant or it expires.
// Completing that stream must not turn a closed grant back into an active URL.
func TestOwnerDeliveryDropsLinksForClosedReceiptDuringVerification(t *testing.T) {
	for _, verb := range []string{"revoke", "expire"} {
		t.Run(verb, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			s, err := OpenPublicationStore(dir, scope(1024))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			now := time.Now().UTC()
			s.now = func() time.Time { return now }
			count := 0
			pub, err := s.Publish(context.Background(), PublicationRequest{Principal: "owner", Audience: "tailnet", Key: "race", TTL: time.Minute, Files: []PublicationInput{fixture("notes.txt", "hello", &count)}})
			if err != nil {
				t.Fatal(err)
			}
			v, err := NewPublicationVerifier("https://node.tail.ts.net:8448")
			if err != nil {
				t.Fatal(err)
			}
			handler := s.DownloadHandler(func(*http.Request) (string, bool) { return "tailnet", true })
			v.client.Transport = publicationRoundTrip(func(r *http.Request) (*http.Response, error) {
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, r)
				if r.Method == "GET" && r.Header.Get("Range") == "" {
					switch verb {
					case "revoke":
						if err := s.Revoke("owner", pub.ID); err != nil {
							t.Fatal(err)
						}
					case "expire":
						now = now.Add(2 * time.Minute)
					}
				}
				return w.Result(), nil
			})
			delivery, err := NewOwnerDelivery(s, v, func(context.Context, PublishSelection, func(PublicationGrant) error) error {
				t.Fatal("status dispatched a mutation")
				return errors.New("unreachable")
			})
			if err != nil {
				t.Fatal(err)
			}
			out, err := delivery.Status(context.Background(), "owner", pub.ID, "", true)
			want := "REVOKED"
			if verb == "expire" {
				want = "EXPIRED"
			}
			if err != nil || out.Status != want || len(out.Downloads) != 0 || out.HTTPCheck == "PASS" {
				t.Fatalf("closed receipt returned a link: %+v %v", out, err)
			}
		})
	}
}
