package archlint

import (
	"strings"
	"testing"
)

func TestFastLaneAllowed(t *testing.T) {
	for _, path := range trainOnlyPaths {
		prefix, wildcard := strings.CutSuffix(path, "*")
		names := []string{prefix, prefix + "/changed.go"}
		if wildcard {
			names = append(names, prefix+"_other.go")
		}
		for _, name := range names {
			if ok, reason := FastLaneAllowed([]string{"internal/cardflag/flags.go", name}); ok || !strings.Contains(reason, name) {
				t.Errorf("%q: allowed=%v, reason=%q", name, ok, reason)
			}
		}
	}
	for _, name := range []string{"", ".", "../go.mod", "/go.mod", "go.mod/../go.sum", "internal\\rootbroker\\health.go"} {
		if ok, _ := FastLaneAllowed([]string{name}); ok {
			t.Errorf("accepted invalid repository path %q", name)
		}
	}
	if ok, reason := FastLaneAllowed([]string{"internal/cardflag/flags.go", "docs/go.mod.md", "internal/rootbroker_test/tool.go"}); !ok || reason != "" {
		t.Fatalf("ordinary card: allowed=%v, reason=%q", ok, reason)
	}
}
