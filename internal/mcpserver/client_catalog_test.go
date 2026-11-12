package mcpserver

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClientCatalogFindsWhatAStaleClientCannotSee(t *testing.T) {
	path := filepath.Join(t.TempDir(), "client-catalog.json")
	c := newClientCatalog(path)
	now := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	clientCatalogNow = func() time.Time { return now.Add(time.Hour) }
	t.Cleanup(func() { clientCatalogNow = time.Now })
	// Two pages of one listing, then a second client with everything.
	c.observe("s1", "openai-mcp", "1.0", true, false, []string{"exec_start", "job_output"}, now)
	c.observe("s1", "openai-mcp", "1.0", false, true, []string{"fs_read"}, now)
	c.observe("s2", "claude-code", "2.1", true, true, []string{"exec_start", "fs_read", "job_output", "tool_invoke"}, now)
	current := []string{"exec_start", "fs_read", "job_output", "tool_invoke"}

	st := newClientCatalog(path).status(current) // reloaded from disk
	if len(st.Clients) != 2 || !strings.Contains(st.NextAction, "refresh") {
		t.Fatal(st)
	}
	chat, claude := st.Clients[1], st.Clients[0]
	if chat.Client != "openai-mcp" || !chat.Stale || chat.MissingCount != 1 || chat.Missing[0] != "tool_invoke" || chat.ToolsSeen != 3 {
		t.Fatalf("stale client: %+v", chat)
	}
	if claude.Stale || claude.Lists != 1 {
		t.Fatalf("complete client: %+v", claude)
	}
	// MCP-181: a client silent for days keeps its record but stops asking
	// for a refresh and no longer drives the catalog health.
	clientCatalogNow = func() time.Time { return now.Add(clientCatalogFresh + time.Hour) }
	old := newClientCatalog(path).status(current)
	if !old.Clients[1].Historical || !old.Clients[1].Stale || old.Clients[1].ClientRefreshNeeded || strings.Contains(old.NextAction, "refresh") {
		t.Fatalf("a long-silent client still drives the catalog: %+v", old)
	}
	if h := newClientCatalog(path).health(current, nil, "m"); h.ClientRefreshNeeded != nil || h.ExposedCount != nil {
		t.Fatalf("historical clients must not count in health: %+v", h)
	}
	clientCatalogNow = func() time.Time { return now.Add(time.Hour) }
	// A refreshed connector clears the finding.
	c.observe("s3", "openai-mcp", "1.1", true, true, current, now.Add(time.Hour))
	if st := c.status(current); st.Clients[1].Stale || st.Clients[1].Lists != 2 || st.Clients[1].Version != "1.1" {
		t.Fatalf("refresh not recorded: %+v", st.Clients[1])
	}
}

func TestToolsListIsRecordedForTheConnectedClient(t *testing.T) {
	c := catalogClient(t, nil)
	tools := catalogTools(t, c)
	st := catalogCall(t, c, "client_catalog_status", map[string]any{})
	clients, _ := st["clients"].([]any)
	if len(clients) != 1 {
		t.Fatal("tools/list not recorded", st)
	}
	got := clients[0].(map[string]any)
	if int(got["tools_seen"].(float64)) != len(tools) || got["stale"] != false {
		t.Fatal(got)
	}
	boot := catalogCall(t, c, "capabilities_bootstrap", map[string]any{})
	if boot["client_snapshot"] != nil {
		t.Fatal("complete client told it is stale", boot["client_snapshot"])
	}
}
