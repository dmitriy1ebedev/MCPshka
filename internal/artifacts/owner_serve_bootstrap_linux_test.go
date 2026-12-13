package artifacts

import (
	"encoding/json"
	"testing"
)

func TestOwnerServeBootstrapDaemonIdentity(t *testing.T) {
	const host = "appliance.example.ts.net"
	const login = "owner@example.test"
	raw := []byte(`{"Version":"1.106.5-example","BackendState":"Running","Self":{"DNSName":"appliance.example.ts.net.","UserID":42},"User":{"42":{"LoginName":"owner@example.test"}}}`)
	var status ownerServeDaemonStatus
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatal(err)
	}
	cfg := OwnerArtifactProvision{TailscaleVersion: "1.106.5", Audience: login}
	if err := status.verify(cfg, host); err != nil {
		t.Fatal(err)
	}
	if err := status.verify(cfg, "other.example.ts.net"); err == nil {
		t.Fatal("wrong node accepted")
	}
	cfg.Audience = "different@example.test"
	if err := status.verify(cfg, host); err == nil {
		t.Fatal("different account accepted")
	}
	cfg.Audience = login
	status.Self.Tags = []string{"tag:appliance"}
	if err := status.verify(cfg, host); err == nil {
		t.Fatal("a tagged node was accepted as an owner probe")
	}
}
