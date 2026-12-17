package mcpserver

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"mcpshka/internal/tooldef"
	"strings"
	"testing"
)

func TestOwnerArtifactToolsAreKnownButUnprovisioned(t *testing.T) {
	client := fullCatalogClient(t)
	found := map[string]bool{}
	for _, tool := range catalogTools(t, client) {
		found[tool.Name] = true
	}
	for _, name := range []string{"artifact_publish", "artifact_publication_status", "artifact_revoke"} {
		if !found[name] {
			t.Fatalf("missing stable tool %q", name)
		}
	}
	r, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: "artifact_publication_status", Arguments: map[string]any{"idempotency_key": "unprovisioned-test"}})
	if err != nil || !r.IsError || !strings.Contains(tooldef.MCPErrorText(r), "ARTIFACT_INGRESS_UNAVAILABLE") {
		t.Fatalf("unprovisioned endpoint did not fail closed: %+v %v", r, err)
	}
}
