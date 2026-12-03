package opencore

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// R10: tests and documents carry only documentation values (RFC 5737
// addresses, example.test names), so the export needs no rewriting there.
// The private rules live only on the host; CI without them skips.
func TestNoOwnerIdentifiersInTestsAndDocs(t *testing.T) {
	raw, err := os.ReadFile(ExtraPath)
	if err != nil {
		t.Skip("private identifier rules are not on this host")
	}
	rules, err := decodeRules(raw)
	if err != nil {
		t.Fatal("identifier rules unreadable")
	}
	rules = normalize(rules)
	root, _ := filepath.Abs("../..")
	out, err := exec.Command("git", "-c", "safe.directory=*", "-C", root, "ls-files", "-z").Output()
	if err != nil {
		t.Skip("git ls-files unavailable")
	}
	// R10 step 2: the whole tree — code, tests, docs, packaging — carries no
	// owner value; the box's own live in /etc/mcpshka/site.d (internal/site).
	var bad []string
	for _, f := range strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			continue
		}
		if bytes.IndexByte(data[:min(len(data), 8<<10)], 0) >= 0 {
			continue
		}
		low := bytes.ToLower(data)
		for _, r := range rules {
			if at := identifierIndex(low, []byte(strings.ToLower(r.From))); at >= 0 {
				bad = append(bad, fmt.Sprintf("%s:%d", f, bytes.Count(low[:at], []byte{'\n'})+1))
				break
			}
		}
	}
	if len(bad) > 0 {
		t.Fatalf("owner identifiers in tracked files (use 192.0.2.x, example.test): %s", strings.Join(bad, ", "))
	}
}
