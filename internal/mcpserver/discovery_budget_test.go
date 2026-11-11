package mcpserver

import (
	"encoding/json"
	"testing"
)

// ROADMAP S5.CM baseline: what a client pays to learn the catalog. The whole
// tools/list against capabilities_bootstrap plus one resolved operation as a
// TypeScript declaration. The numbers are logged for the release notes; the
// compact path must stay under a fifth of the full listing.
func TestDiscoveryBudgetBootstrapVersusToolsList(t *testing.T) {
	c := catalogClient(t, nil)
	size := func(v any) int {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return len(raw)
	}
	tools := catalogTools(t, c)
	list := size(tools)
	boot := size(catalogCall(t, c, "capabilities_bootstrap", map[string]any{}))
	schema := size(catalogCall(t, c, "tool_resolve", map[string]any{"goal": "project_test"}))
	compact := size(catalogCall(t, c, "tool_resolve", map[string]any{"goal": "project_test", "compact": true}))
	ts := size(catalogCall(t, c, "tool_resolve", map[string]any{"goal": "project_test", "compact": true, "format": "ts"}))
	t.Logf("tools/list: %d tools, %d bytes (~%d tokens); bootstrap %d; resolve one tool: full %d, compact %d, compact+ts %d bytes", len(tools), list, list/4, boot, schema, compact, ts)
	if (boot+ts)*5 > list {
		t.Fatalf("bootstrap+resolve(ts) = %d bytes is over a fifth of tools/list (%d)", boot+ts, list)
	}
	if ts >= compact {
		t.Fatalf("ts answer (%d) is not smaller than the compact schema answer (%d)", ts, compact)
	}
}
