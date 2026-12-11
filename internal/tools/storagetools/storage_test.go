package storagetools

import (
	"strings"
	"testing"

	"mcpshka/internal/policy"
)

func TestUploadSourceNeedsExactlyOne(t *testing.T) {
	for _, in := range []Input{{}, {File: "/a", ArtifactID: "b"}, {Document: "/d", File: "/a"}} {
		if _, _, _, err := source(nil, nil, "o", in); err == nil || !strings.Contains(err.Error(), "exactly one") {
			t.Fatalf("%+v: %v", in, err)
		}
	}
}

func TestUploadFileNeedsKeyAndAllowedRoot(t *testing.T) {
	dir := t.TempDir()
	pol := &policy.Policy{AllowedWorkdirs: []string{dir}, DeniedCommands: map[string]struct{}{}}
	if _, err := importFile(nil, pol, "o", "", dir+"/x"); err == nil || !strings.Contains(err.Error(), "idempotency_key") {
		t.Fatalf("no key: %v", err)
	}
	if _, err := importFile(nil, pol, "o", "k", "/etc/hostname"); err == nil {
		t.Fatal("file outside allowed roots accepted")
	}
}
