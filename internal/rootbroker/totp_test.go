package rootbroker

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRootTaskRejectsUnscopedAndUnexpectedActions(t *testing.T) {
	id := strings.Repeat("a", 32)
	digest := strings.Repeat("b", 64)
	if err := validateTaskFields(id, "homeassistant_automations", digest, digest); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"", "root", "shell", "all", "/", "homeassistant"} {
		if err := validateTaskFields(id, scope, digest, digest); err == nil {
			t.Fatalf("accepted privileged scope %q", scope)
		}
	}
	if err := validateTaskFields("../escape", "homeassistant_automations", digest, digest); err == nil {
		t.Fatal("path escape accepted")
	}
	if err := validateTaskFields(id, "homeassistant_automations", "notahash", digest); err == nil {
		t.Fatal("unbound plan accepted")
	}
	if _, err := RunRootTask(context.Background(), []string{"execute", "shell", id, "caller"}); err == nil {
		t.Fatal("arbitrary shell admitted")
	}
	if _, err := RunRootTask(context.Background(), []string{"inspect", "extra"}); err == nil {
		t.Fatal("inspect accepted arguments")
	}
}
func TestTaskPermitExpiryAndOwner(t *testing.T) {
	now := time.Now()
	p := rootTaskPermit{ID: strings.Repeat("a", 32), Owner: "local-stdio", Scope: "homeassistant_automations", State: "authorized", ExpiresAt: now.Add(60 * time.Minute)}
	if err := validateTaskAccess(p, "local-stdio", now); err != nil {
		t.Fatal(err)
	}
	if err := validateTaskAccess(p, "other", now); err == nil {
		t.Fatal("foreign actor accepted")
	}
	if err := validateTaskAccess(p, "local-stdio", now.Add(61*time.Minute)); err == nil {
		t.Fatal("expired task accepted")
	}
	p.State = "revoked"
	if err := validateTaskAccess(p, "local-stdio", now); err == nil {
		t.Fatal("revoked task accepted")
	}
}
func TestHAStagingRequiresListUniqueIDs(t *testing.T) {
	good := []byte("- id: first\n  alias: First\n  triggers: []\n  actions: []\n- id: second\n  alias: Second\n  triggers: []\n  actions: []\n")
	if err := validateHAContent(context.Background(), good); err != nil {
		t.Fatalf("valid HA automations rejected: %v", err)
	}
	for _, bad := range []string{"id: single\n", "- id: duplicate\n- id: duplicate\n", "- id: valid\n- without: id\n", "- id: [broken\n"} {
		if err := validateHAContent(context.Background(), []byte(bad)); err == nil {
			t.Fatalf("invalid HA YAML accepted: %s", bad)
		}
	}
}
