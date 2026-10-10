package protectedcore

import "testing"

func TestComponentsContainRequiredProtectedCore(t *testing.T) {
	required := map[string]bool{
		"auth":                    false,
		"policy":                  false,
		"approval":                false,
		"updater":                 false,
		"rescue":                  false,
		"privileged-broker":       false,
		"protected-core-manifest": false,
	}
	seen := map[string]struct{}{}
	for _, item := range Components() {
		if _, exists := seen[item.Name]; exists {
			t.Fatalf("duplicate component %q", item.Name)
		}
		seen[item.Name] = struct{}{}
		if _, ok := required[item.Name]; ok {
			required[item.Name] = true
		}
	}
	for name, ok := range required {
		if !ok {
			t.Fatalf("required protected-core component missing: %s", name)
		}
	}
}

func TestProtectedPathClassification(t *testing.T) {
	for _, path := range []string{
		"/etc/mcpshka/auth.json",
		"/etc/mcpshka/mcp-auth-header",
		"/usr/local/bin/mcpshka",
		"/etc/systemd/system/mcpshka.service",
		"/usr/local/libexec/mcpshka-broker",
		"/var/lib/mcpshka-executor/state.db",
		"/usr/local/libexec/diag-traffic-route-observe",
		"/var/lib/diag/traffic-runs",
		"/etc/mcpshka/broker.json",
	} {
		if !RuntimePathProtected(path) {
			t.Fatalf("runtime path not protected: %s", path)
		}
	}
	if RuntimePathProtected("/root/repos/mcpshka/README.md") {
		t.Fatal("normal repository path unexpectedly protected as runtime")
	}

	for _, path := range []string{
		"internal/authn/authn.go",
		"internal/policy/policy.go",
		"internal/approval/store.go",
		"internal/deploy/deploy.go",
		"internal/rootbroker/rootbroker.go",
		"internal/executor/worker.go",
		"internal/brokerclient/client.go",
		"packaging/native/install-broker.sh",
		"packaging/native/diag-traffic-route-observe.py",
		"internal/protectedcore/protectedcore.go",
	} {
		if !SourcePathProtected(path) {
			t.Fatalf("source path not protected: %s", path)
		}
	}
	if SourcePathProtected("internal/dockerops/docker.go") {
		t.Fatal("normal source path unexpectedly protected")
	}
}
