package distributedci

import (
	"strings"
	"testing"
)

func TestFailureExcerptKeepsOnlyFailedTests(t *testing.T) {
	raw := []byte(`{"Action":"output","Package":"p","Test":"TestOK","Output":"fine\n"}
{"Action":"pass","Package":"p","Test":"TestOK"}
{"Action":"output","Package":"p","Test":"TestBad","Output":"x_test.go:9: boom\n"}
{"Action":"fail","Package":"p","Test":"TestBad"}
`)
	got := failureExcerpt(raw, 1024)
	if !strings.Contains(got, "boom") || strings.Contains(got, "fine") {
		t.Fatalf("excerpt: %q", got)
	}
	if got := failureExcerpt([]byte("vet: x.go:1: bad"), 5); got != ": bad" {
		t.Fatalf("plain tail: %q", got)
	}
}
