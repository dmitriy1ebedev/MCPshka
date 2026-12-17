package hostboot

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func TestBootUnitsStartBeforeMultiUser(t *testing.T) {
	units := map[string]string{
		"systemd/mcpshka-broker.service":     "",
		"systemd/mcpshka.service":            "mcpshka-broker.service",
		"systemd/mcpshka-oob-tunnel.service": "",
		"tunnel/mcpshka-tunnel.service":      "mcpshka.service",
	}
	for unit, parent := range units {
		t.Run(unit, func(t *testing.T) {
			raw, err := os.ReadFile("../../packaging/" + unit)
			if err != nil {
				t.Fatal(err)
			}
			directives := map[string][]string{}
			for _, line := range strings.Split(string(raw), "\n") {
				if key, value, ok := strings.Cut(line, "="); ok {
					directives[key] = append(directives[key], strings.Fields(value)...)
				}
			}
			if !slices.Contains(directives["Before"], "multi-user.target") ||
				!slices.Contains(directives["WantedBy"], "multi-user.target") {
				t.Fatal("unit must be ordered before and pulled in by multi-user.target")
			}
			for _, key := range []string{"After", "Requires", "Wants"} {
				for _, dep := range directives[key] {
					if strings.HasPrefix(dep, "lane") || slices.Contains([]string{"multi-user.target", "network-online.target", "docker.service"}, dep) {
						t.Errorf("%s unexpectedly pulls in or waits for %s", key, dep)
					}
				}
			}
			// P2-2: the tunnel only Wants mcpshka.service, so a binary swap
			// restarting the server does not stop the tunnel.
			if parent != "" && (!slices.Contains(append(directives["Requires"], directives["Wants"]...), parent) || !slices.Contains(directives["After"], parent)) {
				t.Errorf("missing dependency or ordering on %s", parent)
			}
		})
	}
}
