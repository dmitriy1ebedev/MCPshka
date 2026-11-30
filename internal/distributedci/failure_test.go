package distributedci

import (
	"strings"
	"testing"
	"unicode/utf8"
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

func TestLogFailure(t *testing.T) {
	const stamp = "2026-11-30T12:30:00.123Z "
	raw := "outside\n" + stamp + "MCPSHKA_SHARD_FAILURE begin\n" + stamp + "case_test.go:42: expected result\n" +
		stamp + strings.Repeat("я", FailureLimit) + "\n" + stamp + "MCPSHKA_SHARD_FAILURE end\noutside"
	got := LogFailure(raw)
	if !strings.HasPrefix(got, "case_test.go:42: expected result\n") || strings.Contains(got, stamp) || len(got) > FailureLimit || !utf8.ValidString(got) {
		t.Fatalf("bad excerpt (%d bytes): %.80q", len(got), got)
	}
	if got := LogFailure("MCPSHKA_SHARD_FAILURE begin\nunclosed\n"); got != "" {
		t.Fatal("incomplete block accepted")
	}
	line := (Observation{Provider: "github", FailedPackages: []string{"mcpshka/example"}, Failure: "case_test.go:42\ntoken=fixture"}).FailureDetail()
	if !strings.Contains(line, "mcpshka/example") || !strings.Contains(line, "case_test.go:42") || strings.ContainsAny(line, "\r\n") || strings.Contains(line, "fixture") {
		t.Fatal(line)
	}
}
