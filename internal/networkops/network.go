package networkops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	commandTimeout  = 15 * time.Second
	maxCommandBytes = 128 * 1024
	maxLinks        = 64
	maxRoutes       = 256
	maxSockets      = 256
	maxDNSBytes     = 64 * 1024
)

type Link struct {
	Name      string   `json:"name"`
	Index     int      `json:"index"`
	State     string   `json:"state,omitempty"`
	MTU       int      `json:"mtu,omitempty"`
	Addresses []string `json:"addresses,omitempty"`
}

type Route struct {
	Family      string `json:"family,omitempty"`
	Destination string `json:"destination,omitempty"`
	Gateway     string `json:"gateway,omitempty"`
	Device      string `json:"device,omitempty"`
	Metric      int    `json:"metric,omitempty"`
}

type DNS struct {
	Nameservers []string `json:"nameservers,omitempty"`
	Search      []string `json:"search,omitempty"`
	Options     []string `json:"options,omitempty"`
}

type Socket struct {
	Protocol string `json:"protocol"`
	State    string `json:"state"`
	Local    string `json:"local"`
}

type Snapshot struct {
	CapturedAt time.Time `json:"captured_at"`
	Links      []Link    `json:"links"`
	Routes     []Route   `json:"routes"`
	DNS        DNS       `json:"dns"`
	Sockets    []Socket  `json:"sockets"`
	Truncated  bool      `json:"truncated"`
	Warnings   []string  `json:"warnings,omitempty"`
}

type runner func(context.Context, string, int, ...string) ([]byte, bool, error)
type reader func(string, int) ([]byte, bool, error)

type Service struct {
	run          runner
	read         reader
	ipPath       string
	ssPath       string
	procFallback bool
}

func New() *Service {
	return &Service{
		run:          runBounded,
		read:         readBounded,
		ipPath:       firstExisting("/usr/sbin/ip", "/usr/bin/ip", "/sbin/ip", "/bin/ip"),
		ssPath:       firstExisting("/usr/bin/ss", "/usr/sbin/ss", "/bin/ss", "/sbin/ss"),
		procFallback: true,
	}
}

func newService(run runner, read reader, ipPath, ssPath string) *Service {
	return &Service{run: run, read: read, ipPath: ipPath, ssPath: ssPath}
}

func (s *Service) Snapshot(ctx context.Context) (Snapshot, error) {
	out, err := s.snapshotCommands(ctx)
	if err == nil || !s.procFallback {
		return out, err
	}
	fallback, fallbackErr := s.snapshotProc()
	if fallbackErr != nil {
		return Snapshot{}, fmt.Errorf("command snapshot failed: %v; proc/sysfs fallback failed: %w", err, fallbackErr)
	}
	fallback.Warnings = append(fallback.Warnings, "command snapshot unavailable; used proc/sysfs fallback")
	return fallback, nil
}

func (s *Service) snapshotCommands(ctx context.Context) (Snapshot, error) {
	out := Snapshot{CapturedAt: time.Now().UTC()}
	if s.ipPath == "" {
		return Snapshot{}, errors.New("ip command not found")
	}
	if s.ssPath == "" {
		return Snapshot{}, errors.New("ss command not found")
	}

	child, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()

	if raw, truncated, err := s.run(child, s.ipPath, maxCommandBytes, "-j", "address", "show"); err != nil {
		return Snapshot{}, fmt.Errorf("ip address: %w: %s", err, bounded(raw))
	} else if truncated {
		out.Truncated = true
		out.Warnings = append(out.Warnings, "ip address output truncated")
	} else if links, err := parseLinks(raw); err != nil {
		return Snapshot{}, err
	} else {
		if len(links) > maxLinks {
			links = links[:maxLinks]
			out.Truncated = true
		}
		out.Links = links
	}

	if raw, truncated, err := s.run(child, s.ipPath, maxCommandBytes, "-j", "route", "show", "table", "all"); err != nil {
		out.Warnings = append(out.Warnings, "routes: "+err.Error())
	} else if truncated {
		out.Truncated = true
		out.Warnings = append(out.Warnings, "route output truncated")
	} else if routes, err := parseRoutes(raw); err != nil {
		out.Warnings = append(out.Warnings, "routes: "+err.Error())
	} else {
		if len(routes) > maxRoutes {
			routes = routes[:maxRoutes]
			out.Truncated = true
		}
		out.Routes = routes
	}

	if raw, truncated, err := s.read("/etc/resolv.conf", maxDNSBytes); err != nil {
		out.Warnings = append(out.Warnings, "dns: "+err.Error())
	} else {
		out.DNS = parseDNS(raw)
		out.Truncated = out.Truncated || truncated
	}

	if raw, truncated, err := s.run(child, s.ssPath, maxCommandBytes, "-H", "-lntu"); err != nil {
		out.Warnings = append(out.Warnings, "sockets: "+err.Error())
	} else {
		sockets := parseSockets(raw)
		if len(sockets) > maxSockets {
			sockets = sockets[:maxSockets]
			truncated = true
		}
		out.Sockets = sockets
		out.Truncated = out.Truncated || truncated
	}

	return out, nil
}

func parseLinks(raw []byte) ([]Link, error) {
	var rows []struct {
		IfIndex   int    `json:"ifindex"`
		IfName    string `json:"ifname"`
		OperState string `json:"operstate"`
		MTU       int    `json:"mtu"`
		AddrInfo  []struct {
			Local     string `json:"local"`
			PrefixLen int    `json:"prefixlen"`
		} `json:"addr_info"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode ip address: %w", err)
	}
	out := make([]Link, 0, len(rows))
	for _, row := range rows {
		if row.IfName == "" {
			continue
		}
		item := Link{Name: row.IfName, Index: row.IfIndex, State: strings.ToLower(row.OperState), MTU: row.MTU}
		for _, addr := range row.AddrInfo {
			if net.ParseIP(addr.Local) == nil || len(item.Addresses) >= 16 {
				continue
			}
			item.Addresses = append(item.Addresses, addr.Local+"/"+strconv.Itoa(addr.PrefixLen))
		}
		out = append(out, item)
	}
	return out, nil
}

func parseRoutes(raw []byte) ([]Route, error) {
	var rows []struct {
		Dst     string `json:"dst"`
		Gateway string `json:"gateway"`
		Dev     string `json:"dev"`
		Metric  int    `json:"metric"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode routes: %w", err)
	}
	out := make([]Route, 0, len(rows))
	for _, row := range rows {
		dst := row.Dst
		if dst == "" {
			dst = "default"
		}
		family := "ipv4"
		check := strings.TrimSuffix(dst, "/0")
		if row.Gateway != "" {
			check = row.Gateway
		}
		if ip := net.ParseIP(check); ip != nil && ip.To4() == nil {
			family = "ipv6"
		} else if strings.Contains(dst, ":") {
			family = "ipv6"
		}
		out = append(out, Route{
			Family: family, Destination: dst, Gateway: row.Gateway, Device: row.Dev, Metric: row.Metric,
		})
	}
	return out, nil
}

func parseDNS(raw []byte) DNS {
	var out DNS
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch fields[0] {
		case "nameserver":
			if len(out.Nameservers) < 8 && net.ParseIP(fields[1]) != nil {
				out.Nameservers = append(out.Nameservers, fields[1])
			}
		case "search", "domain":
			for _, value := range fields[1:] {
				if len(out.Search) >= 16 {
					break
				}
				out.Search = append(out.Search, value)
			}
		case "options":
			for _, value := range fields[1:] {
				if len(out.Options) >= 16 {
					break
				}
				out.Options = append(out.Options, value)
			}
		}
	}
	return out
}

func parseSockets(raw []byte) []Socket {
	var out []Socket
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		out = append(out, Socket{
			Protocol: fields[0],
			State:    strings.ToLower(fields[1]),
			Local:    fields[4],
		})
	}
	return out
}

func firstExisting(paths ...string) string {
	for _, path := range paths {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() {
			return path
		}
	}
	return ""
}

type cappedBuffer struct {
	mu        sync.Mutex
	limit     int
	buf       []byte
	truncated bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	remaining := b.limit - len(b.buf)
	if remaining > 0 {
		keep := len(p)
		if keep > remaining {
			keep = remaining
		}
		b.buf = append(b.buf, p[:keep]...)
	}
	if remaining <= 0 || len(p) > remaining {
		b.truncated = true
	}
	return len(p), nil
}

func runBounded(ctx context.Context, path string, maxBytes int, args ...string) ([]byte, bool, error) {
	buf := &cappedBuffer{limit: maxBytes}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdout = buf
	cmd.Stderr = buf
	err := cmd.Run()
	return append([]byte(nil), buf.buf...), buf.truncated, err
}

func readBounded(path string, maxBytes int) ([]byte, bool, error) {
	if maxBytes <= 0 {
		return nil, false, errors.New("invalid byte limit")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	buf := make([]byte, maxBytes+1)
	n, err := f.Read(buf)
	if err != nil && n == 0 {
		return nil, false, err
	}
	truncated := n > maxBytes
	if truncated {
		n = maxBytes
	}
	return buf[:n], truncated, nil
}

func bounded(data []byte) string {
	if len(data) > 2048 {
		data = data[:2048]
	}
	return strings.TrimSpace(string(data))
}
