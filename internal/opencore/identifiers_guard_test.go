package opencore

import (
	"encoding/json"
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
	var rules []Rule
	if json.Unmarshal(raw, &rules) != nil {
		var wrapped struct{ Rules []Rule }
		if json.Unmarshal(raw, &wrapped) != nil {
			t.Fatal("identifier rules unreadable")
		}
		rules = wrapped.Rules
	}
	rules = normalize(rules)
	root, _ := filepath.Abs("../..")
	out, err := exec.Command("git", "-c", "safe.directory=*", "-C", root, "ls-files").Output()
	if err != nil {
		t.Skip("git ls-files unavailable")
	}
	// R10 step 2: the whole tree — code, tests, docs, packaging — carries no
	// owner value; the box's own live in /etc/mcpshka/site.d (internal/site).
	var bad []string
	for _, f := range strings.Fields(string(out)) {
		data, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			continue
		}
		for i, line := range strings.Split(string(data), "\n") {
			if _, hit := apply([]byte(line), rules); hit {
				bad = append(bad, fmt.Sprintf("%s:%d", f, i+1))
				break
			}
		}
	}
	if len(bad) > 0 {
		t.Fatalf("owner identifiers in tests/docs (use 192.0.2.x, example.test): %s", strings.Join(bad, ", "))
	}
}
