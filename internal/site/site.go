// Package site is the owner's overlay (R10): host names, addresses and IDs
// of one installation live in /etc/mcpshka/site.d/*.env on the host (or a
// private repo), never in the core tree. The core asks by key and gets a
// documentation-safe default (RFC 5737 / RFC 6761) when the overlay is absent,
// so the exported tree is the tree as is.
package site

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Keys of the overlay. Defaults are documentation values, never real ones.
const (
	HostName        = "MCPSHKA_SITE_HOST"         // short host name of the box
	Tailnet         = "MCPSHKA_SITE_TAILNET"      // Tailscale MagicDNS suffix
	LANIP           = "MCPSHKA_SITE_LAN_IP"       // the box on the home LAN
	TailscaleIP     = "MCPSHKA_SITE_TAILSCALE_IP" // the box in the tailnet
	DriveFolder     = "MCPSHKA_SITE_DRIVE_FOLDER" // Google Drive folder of state backups
	CaddyBridgeIP   = "MCPSHKA_SITE_CADDY_BRIDGE_IP"
	GitVerseCIRepo  = "MCPSHKA_SITE_GITVERSE_CI_REPO"
	MosHubCIProject = "MCPSHKA_SITE_MOSHUB_CI_PROJECT"
)

var defaults = map[string]string{
	HostName:      "node",
	Tailnet:       "example.test",
	LANIP:         "192.0.2.10",
	TailscaleIP:   "198.51.100.10",
	CaddyBridgeIP: "172.17.0.1",
}

// Dir is the overlay directory; MCPSHKA_SITE_DIR overrides it (tests).
func Dir() string {
	if d := os.Getenv("MCPSHKA_SITE_DIR"); d != "" {
		return d
	}
	return "/etc/mcpshka/site.d"
}

// Value reads key from the overlay; later files win; the default otherwise.
func Value(key string) string {
	files, _ := filepath.Glob(filepath.Join(Dir(), "*.env"))
	sort.Strings(files)
	out := defaults[key]
	for _, f := range files {
		if v, ok := lookup(f, key); ok {
			out = v
		}
	}
	return out
}

// FQDN is the box's MagicDNS name.
func FQDN() string { return Value(HostName) + "." + Value(Tailnet) }

func lookup(file, key string) (string, bool) {
	f, err := os.Open(file)
	if err != nil {
		return "", false
	}
	defer f.Close()
	value, ok := "", false
	s := bufio.NewScanner(f)
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		k, v, cut := strings.Cut(line, "=")
		if !cut || strings.HasPrefix(line, "#") || strings.TrimSpace(k) != key {
			continue
		}
		value, ok = strings.Trim(strings.TrimSpace(v), `"'`), true
	}
	return value, ok
}
