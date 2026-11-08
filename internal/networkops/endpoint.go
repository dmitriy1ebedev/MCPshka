package networkops

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"strings"
	"time"
)

// EndpointProbe answers "does my own public/tailnet address answer?" from the
// host itself (MCP-116). The local dnsmasq hands the LAN IP back for MagicDNS
// names, so a plain curl to https://<host>.ts.net:8447 from H96 tested the LAN
// path, not the tailnet. The probe resolves through the network named in via.
// Targets are limited to the owner's own endpoints: *.ts.net names and
// private/CGNAT/loopback literals, never arbitrary internet hosts.
type EndpointProbe struct {
	URL        string    `json:"url"`
	Via        string    `json:"via"`
	Resolver   string    `json:"resolver"`
	Addresses  []string  `json:"addresses,omitempty"`
	Dialed     string    `json:"dialed,omitempty"`
	DNSMillis  int64     `json:"dns_ms"`
	TotalMs    int64     `json:"total_ms"`
	TLSVersion string    `json:"tls_version,omitempty"`
	TLSValid   bool      `json:"tls_valid"`
	CertExpiry time.Time `json:"cert_expires_at,omitzero"`
	StatusCode int       `json:"status_code,omitempty"`
	OK         bool      `json:"ok"`
	Stage      string    `json:"failed_stage,omitempty"`
	Error      string    `json:"error,omitempty"`
}

const endpointTimeout = 10 * time.Second

var endpointResolvers = map[string]string{
	"tailnet": "100.100.100.100:53", // MagicDNS
	"public":  "1.1.1.1:53",         // how the internet sees a Funnel name
	"lan":     "",                   // the host's own resolver (dnsmasq)
}

// ProbeEndpoint resolves rawURL through via, dials the first address with the
// original name as SNI/Host and reports DNS, TLS and HTTP status separately.
func ProbeEndpoint(ctx context.Context, rawURL, via string) (out EndpointProbe, err error) {
	u, perr := url.Parse(strings.TrimSpace(rawURL))
	if perr != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return EndpointProbe{}, errors.New("url must be http(s)://host[:port][/path] without credentials")
	}
	host := strings.ToLower(u.Hostname())
	if err := ownEndpoint(host); err != nil {
		return EndpointProbe{}, err
	}
	if via == "" {
		via = "lan"
		if strings.HasSuffix(host, ".ts.net") {
			via = "tailnet"
		}
	}
	server, known := endpointResolvers[via]
	if !known {
		return EndpointProbe{}, errors.New("via must be tailnet, public or lan")
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"https": "443", "http": "80"}[u.Scheme]
	}
	out = EndpointProbe{URL: u.String(), Via: via, Resolver: server}
	if server == "" {
		out.Resolver = "system"
	}
	ctx, cancel := context.WithTimeout(ctx, endpointTimeout)
	defer cancel()
	start := time.Now()
	defer func() { out.TotalMs = time.Since(start).Milliseconds() }()

	var addrs []string
	if via == "tailnet" {
		// The local resolver intercepts even 100.100.100.100:53 and answers
		// with the LAN address; tailscaled's own peer table is authoritative.
		addrs, err = tailnetLookup(ctx, host)
		if err == nil {
			out.Resolver = "tailscale status"
		}
	}
	if len(addrs) == 0 {
		addrs, err = resolveVia(ctx, host, server)
	}
	out.DNSMillis = time.Since(start).Milliseconds()
	if err != nil || len(addrs) == 0 {
		out.Stage, out.Error = "dns", fmt.Sprint("resolve: ", err)
		return out, nil
	}
	out.Addresses = addrs
	out.Dialed = net.JoinHostPort(addrs[0], port)

	dialer := &net.Dialer{}
	transport := &http.Transport{
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, out.Dialed)
		},
		TLSClientConfig:   &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12},
		DisableKeepAlives: true,
		Proxy:             nil,
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	req.Header.Set("User-Agent", "mcpshka-endpoint-probe")
	resp, err := client.Do(req)
	if err != nil {
		out.Stage, out.Error = stageOf(err), err.Error()
		return out, nil
	}
	resp.Body.Close()
	out.StatusCode = resp.StatusCode
	if st := resp.TLS; st != nil {
		out.TLSValid = true // the handshake verified the chain for host
		out.TLSVersion = tls.VersionName(st.Version)
		if len(st.PeerCertificates) > 0 {
			out.CertExpiry = st.PeerCertificates[0].NotAfter.UTC()
		}
	}
	out.OK = resp.StatusCode < 500
	if !out.OK {
		out.Stage = "http"
	}
	return out, nil
}

// ownEndpoint keeps the probe on the owner's own addresses.
func ownEndpoint(host string) error {
	if strings.HasSuffix(host, ".ts.net") || host == "localhost" {
		return nil
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		cgnat := netip.MustParsePrefix("100.64.0.0/10")
		if ip.IsPrivate() || ip.IsLoopback() || cgnat.Contains(ip) || ip.IsLinkLocalUnicast() {
			return nil
		}
	}
	return errors.New("endpoint_probe checks only own endpoints: *.ts.net names or private/tailnet/loopback addresses")
}

var tailscaleStatus = func(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "/usr/bin/tailscale", "status", "--json").Output()
}

// tailnetLookup maps a MagicDNS name to its IPv4 tailnet address from
// tailscaled's own status (self and peers).
func tailnetLookup(ctx context.Context, host string) ([]string, error) {
	raw, err := tailscaleStatus(ctx)
	if err != nil {
		return nil, err
	}
	var st struct {
		Self *struct {
			DNSName      string
			TailscaleIPs []string
		}
		Peer map[string]struct {
			DNSName      string
			TailscaleIPs []string
		}
	}
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	nodes := []struct {
		DNSName      string
		TailscaleIPs []string
	}{}
	if st.Self != nil {
		nodes = append(nodes, *st.Self)
	}
	for _, p := range st.Peer {
		nodes = append(nodes, p)
	}
	for _, n := range nodes {
		if strings.TrimSuffix(strings.ToLower(n.DNSName), ".") != host {
			continue
		}
		for _, ip := range n.TailscaleIPs {
			if a, err := netip.ParseAddr(ip); err == nil && a.Is4() {
				return []string{ip}, nil
			}
		}
	}
	return nil, errors.New("name not in tailnet status")
}

func resolveVia(ctx context.Context, host, server string) ([]string, error) {
	if ip, err := netip.ParseAddr(host); err == nil {
		return []string{ip.String()}, nil
	}
	r := net.DefaultResolver
	if server != "" {
		r = &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server)
		}}
	}
	ips, err := r.LookupIP(ctx, "ip4", host)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		out = append(out, ip.String())
	}
	return out, nil
}

func stageOf(err error) string {
	var cert *tls.CertificateVerificationError
	var opErr *net.OpError
	switch {
	case errors.As(err, &cert), strings.Contains(err.Error(), "tls:"), strings.Contains(err.Error(), "x509:"):
		return "tls"
	case errors.As(err, &opErr) && opErr.Op == "dial":
		return "connect"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	return "http"
}
