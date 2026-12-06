package releaseprep

import (
	"mcpshka/internal/policy"
	"testing"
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
