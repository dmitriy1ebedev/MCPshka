package mcpserver

import (
	"path/filepath"
	"testing"
	"time"
)

func TestClientCatalogDetectsSameNameSchemaDrift(t *testing.T) {
	path := filepath.Join(t.TempDir(), "catalog.json")
	c := newClientCatalog(path)
	names := []string{"project_test"}
	c.observe("session", "codex", "1", true, true, names, time.Now(), map[string]string{"project_test": "old"})
	current := map[string]string{"project_test": "new"}
	view := newClientCatalog(path).status(names, current).Clients[0]
	if view.SchemaMismatch == nil || !*view.SchemaMismatch || !view.Stale || !view.ClientRefreshNeeded || view.MissingCount != 0 {
		t.Fatal("same-name drift hidden", view)
	}
	c.observe("refresh", "codex", "1", true, true, names, time.Now(), current)
	view = c.status(names, current).Clients[0]
	if view.SchemaMismatch == nil || *view.SchemaMismatch || view.Stale {
		t.Fatal("refresh not proven", view)
	}
}

func TestClientCatalogOrphanPageCannotReplaceCompleteEvidence(t *testing.T) {
	c := newClientCatalog("")
	c.observe("new-session", "codex", "1", false, true, []string{"project_test"}, time.Now(), map[string]string{"project_test": "schema"})
	if len(c.status([]string{"project_test"}).Clients) != 0 {
		t.Fatal("orphan page became a complete listing")
	}
}

func TestClientCatalogLegacySchemaEvidenceStaysUnknown(t *testing.T) {
	c := newClientCatalog("")
	names := []string{"project_test"}
	c.observe("session", "legacy", "1", true, true, names, time.Now())
	view := c.status(names, map[string]string{"project_test": "new"}).Clients[0]
	if view.SchemaMismatch != nil {
		t.Fatal("legacy names claimed schema evidence", view)
	}
}
