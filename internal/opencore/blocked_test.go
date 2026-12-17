package opencore

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestBlockedErrorNamesFileLineKindWithoutExcerpt(t *testing.T) {
	var fs []Finding
	for i := 1; i <= 12; i++ {
		fs = append(fs, Finding{File: fmt.Sprintf("internal/x/f%d.go", i), Line: i, Kind: "secret", Excerpt: "ghp_SECRETVALUE"})
	}
	err := error(&BlockedError{Findings: fs})
	if !errors.Is(err, ErrBlocked) {
		t.Fatal("BlockedError must unwrap to ErrBlocked")
	}
	msg := err.Error()
	for _, want := range []string{"internal/x/f1.go:1:secret", "internal/x/f10.go:10:secret", "+2 more"} {
		if !strings.Contains(msg, want) {
			t.Fatalf("%q lacks %q", msg, want)
		}
	}
	if strings.Contains(msg, "SECRETVALUE") || strings.Contains(msg, "f11.go") {
		t.Fatalf("excerpt or hidden finding leaked: %q", msg)
	}
}
