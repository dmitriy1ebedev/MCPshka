package opencore

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ExtraPath holds identifiers the host cannot show by itself (a TV's
// address, a MAC): [{"from": "...", "to": "..."}], service-owned, never in Git.
const ExtraPath = "/var/lib/mcpshka/opencore/identifiers.json"

// HostRules derives the owner identifiers from the live host (state comes
// from the host, not from a hand list): its LAN and tailnet addresses, its
// MagicDNS suffix and the tailnet peers' addresses, plus ExtraPath.
func HostRules(ctx context.Context) []Rule {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var addresses []string
	suffix := ""
	if ifs, err := net.InterfaceAddrs(); err == nil {
		for _, a := range ifs {
			if n, ok := a.(*net.IPNet); ok {
				addresses = append(addresses, n.IP.String())
			}
		}
	}
	if raw, err := exec.CommandContext(ctx, "tailscale", "status", "--json").Output(); err == nil {
		var st struct {
			MagicDNSSuffix string
			Self           struct{ TailscaleIPs []string }
			Peer           map[string]struct{ TailscaleIPs []string }
		}
		if json.Unmarshal(raw, &st) == nil {
			suffix = strings.TrimSuffix(st.MagicDNSSuffix, ".")
			addresses = append(addresses, st.Self.TailscaleIPs...)
			for _, p := range st.Peer {
				addresses = append(addresses, p.TailscaleIPs...)
			}
		}
	}
	rules := addressRules(addresses)
	if strings.HasSuffix(suffix, ".ts.net") {
		rules = append(rules, Rule{From: suffix})
	}
	if raw, err := os.ReadFile(ExtraPath); err == nil {
		if extra, err := decodeRules(raw); err == nil {
			rules = append(rules, extra...)
		}
	}
	return normalize(rules)
}

func decodeRules(raw []byte) ([]Rule, error) {
	var rules []Rule
	if err := json.Unmarshal(raw, &rules); err == nil {
		return rules, nil
	}
	var wrapped struct{ Rules []Rule }
	err := json.Unmarshal(raw, &wrapped)
	return wrapped.Rules, err
}

// addressRules includes LAN, tailnet and ULA addresses. Public addresses
// and Docker's generic bridge are skipped.
func addressRules(addresses []string) []Rule {
	var out []Rule
	for _, s := range addresses {
		ip := net.ParseIP(s)
		if ip == nil {
			continue
		}
		switch v4 := ip.To4(); {
		case v4 != nil && v4[0] == 192 && v4[1] == 168,
			v4 != nil && v4[0] == 10,
			v4 != nil && v4[0] == 100 && v4[1]&0xc0 == 64,
			v4 == nil && ip[0]&0xfe == 0xfc:
			out = append(out, Rule{From: ip.String()})
		}
	}
	return out
}
