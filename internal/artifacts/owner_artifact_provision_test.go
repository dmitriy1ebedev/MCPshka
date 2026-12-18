package artifacts

import (
	"strings"
	"testing"
)

const ownerArtifactProvisionFixture = `{
 "origin":"https://node.tail.ts.net:8448",
 "principal":"owner-tunnel",
 "audience":"owner@example.test",
 "store_dir":"/var/lib/mcpshka/owner-artifacts",
 "socket_dir":"/run/mcpshka/owner-artifacts",
 "tailscale_version":"1.104.4",
 "private_serve_attested":true
}`

func TestOwnerArtifactProvisionFailsClosed(t *testing.T) {
	if _, err := ParseOwnerArtifactProvision([]byte(ownerArtifactProvisionFixture)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(ownerArtifactProvisionFixture, "1.104.4", "1.104.3", 1),
		strings.Replace(ownerArtifactProvisionFixture, "1.104.4", "1.105.0-dev", 1),
		strings.Replace(ownerArtifactProvisionFixture, "true", "false", 1),
		strings.Replace(ownerArtifactProvisionFixture, "owner@example.test", "", 1),
		strings.Replace(ownerArtifactProvisionFixture, "/var/lib/mcpshka/owner-artifacts", "/tmp/mcpshka/owner-artifacts", 1),
		strings.Replace(ownerArtifactProvisionFixture, "/run/mcpshka/owner-artifacts", "/var/lib/mcpshka/owner-artifacts", 1),
		strings.Replace(ownerArtifactProvisionFixture, "node.tail.ts.net", "example.com", 1),
		ownerArtifactProvisionFixture + " {}",
		strings.Replace(ownerArtifactProvisionFixture, `"audience":`, `"unknown":`, 1),
	} {
		if _, err := ParseOwnerArtifactProvision([]byte(bad)); err == nil {
			t.Fatalf("admitted unsafe provision %q", bad)
		}
	}
}
