package releaseprep

import (
	"errors"
	"strings"
	"testing"

	"mcpshka/internal/policy"
)

func TestPreparationDoesNotRequireAnInterpreterException(t *testing.T) {
	if got := policy.Default().ClassifyCommand(Command, []string{"release-artifact", "{}"}); got == policy.ClassPrivileged {
		t.Fatal("native release preparation still requires a forbidden interpreter")
	}
}

func TestArtifactDownloadURLBoundary(t *testing.T) {
	if err := validateURL("https://files.oaiusercontent.com/file?sig=private"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		"http://files.oaiusercontent.com/f",
		"https://127.0.0.1/f",
		"https://example.org/f",
		"https://user@files.oaiusercontent.com/f",
		"https://files.oaiusercontent.com:444/f",
		"https://files.oaiusercontent.com/f#fragment",
	} {
		if validateURL(raw) == nil {
			t.Errorf("accepted download URL %q", raw)
		}
	}
}

func TestArtifactValidationReasons(t *testing.T) {
	for _, tt := range []struct {
		name   string
		url    string
		reason string
	}{
		{"length", strings.Repeat("x", 8193), "artifact URL exceeds length limit"},
		{"whitespace", "https://files.oaiusercontent.com/a b", "artifact URL contains whitespace or control characters"},
		{"host", "https://example.org/file", "artifact URL violates scheme, host, port, userinfo, or fragment policy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateURL(tt.url)
			if !errors.Is(err, errInvalid) || !strings.HasSuffix(err.Error(), ": "+tt.reason) {
				t.Fatalf("got %v, want errInvalid with reason %q", err, tt.reason)
			}
		})
	}
}
