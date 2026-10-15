package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReleaseJobKeepsURLPrivateAndBounded(t *testing.T) {
	in := ReleasePrepareInput{ArtifactURL: "https://files.oaiusercontent.com/file?sig=secret", Version: "0.1.110", CurrentVersion: "0.1.109", SourceDigest: strings.Repeat("a", 64), Receipt: map[string]any{}, IdempotencyKey: "one"}
	args, opts, e := releaseJobInput(in)
	if e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(args)
	if strings.Contains(string(raw), "secret") || opts.Env["MCPSHKA_RELEASE_URL"] != in.ArtifactURL || opts.MemoryLimitBytes != 256<<20 || opts.Timeout.Seconds() != 120 || opts.OutputLimitBytes != 8192 {
		t.Fatal("release privacy or limits lost")
	}
	for _, bad := range []string{"http://files.oaiusercontent.com/f", "https://localhost/f", "https://x@files.oaiusercontent.com/f", "https://files.oaiusercontent.com:444/f"} {
		in.ArtifactURL = bad
		if _, _, e = releaseJobInput(in); e == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}
func TestReleaseStatusRejectsUnrelatedJob(t *testing.T) {
	m := uploadManager(t)
	s, e := m.StoreReceipt("unrelated", nil, m.StateDir(), "{}")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = readRelease(m, s.ID); e == nil {
		t.Fatal("unrelated job accepted")
	}
}
