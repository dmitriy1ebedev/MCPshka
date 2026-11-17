package llmgateway

import (
	"math"
	"regexp"
	"strings"
)

// Egress filter (owner decision 17.11, m-7b7f4331326c / m-7184e949d2d2):
// code and test logs may go to any provider; secrets never. A secret-like
// match refuses the whole send (nothing leaves the host); home LAN IPs and
// MACs are replaced with placeholders, so summaries still make sense.

var denyPatterns = []struct {
	name string
	re   *regexp.Regexp
}{
	{"private_key", regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{"bearer", regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}`)},
	{"authorization", regexp.MustCompile(`(?i)\bauthorization\s*[:=]\s*\S{12,}`)},
	{"cookie", regexp.MustCompile(`(?i)\b(set-)?cookie\s*:\s*\S+=\S{8,}`)},
	{"assignment", regexp.MustCompile(`(?i)\b[a-z0-9_.-]*(password|passwd|secret|token|api[_-]?key|psk|private[_-]?key|client[_-]?secret)[a-z0-9_.-]*["']?\s*[:=]\s*["']?[^\s"',;]{6,}`)},
	{"jwt", regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)},
	{"provider_key", regexp.MustCompile(`\b(sk-[A-Za-z0-9_-]{20,}|ghp_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|glpat-[A-Za-z0-9_-]{20,}|xox[abp]-[A-Za-z0-9-]{20,}|AKIA[0-9A-Z]{16}|AIza[0-9A-Za-z_-]{35}|tskey-[A-Za-z0-9-]{20,})`)},
	{"wireguard_key", regexp.MustCompile(`(?i)\b(privatekey|presharedkey)\s*=\s*[A-Za-z0-9+/]{42,44}=`)},
	{"secret_path", regexp.MustCompile(`(/etc/(shadow|mcpshka/|diag/ha\.token|lane/)|/var/lib/mcpshka/secrets/|\.env\b|/root/\.ssh/)`)},
}

var (
	privIPv4 = regexp.MustCompile(`\b(10\.\d{1,3}\.\d{1,3}\.\d{1,3}|192\.168\.\d{1,3}\.\d{1,3}|172\.(1[6-9]|2\d|3[01])\.\d{1,3}\.\d{1,3}|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7])\.\d{1,3}\.\d{1,3})\b`)
	email    = regexp.MustCompile(`(?i)\b[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}\b`)
	macAddr  = regexp.MustCompile(`(?i)\b(?:[0-9a-f]{2}[:-]){5}[0-9a-f]{2}\b`)
	word     = regexp.MustCompile(`[A-Za-z0-9+/=_-]{32,}`)
	hexOnly  = regexp.MustCompile(`^[0-9a-f]{32,64}$`)
)

// Verdict is the filter's decision for one outgoing text.
type Verdict struct {
	Allowed    bool     `json:"allowed"`
	Reasons    []string `json:"reasons,omitempty"`
	Redactions int      `json:"redactions"`
	Text       string   `json:"-"`
}

// Filter decides whether text may leave the host and returns the redacted text.
func Filter(text string) Verdict {
	v := Verdict{Allowed: true}
	for _, p := range denyPatterns {
		if p.re.MatchString(text) {
			v.Allowed = false
			v.Reasons = append(v.Reasons, p.name)
		}
	}
	for _, w := range word.FindAllString(text, -1) {
		// git SHAs and sha256 digests are hex and public; long mixed-case
		// high-entropy runs are what keys and tokens look like.
		if hexOnly.MatchString(w) || strings.Trim(w, "-_=/") == "" {
			continue
		}
		if entropy(w) >= 4.3 {
			v.Allowed = false
			v.Reasons = append(v.Reasons, "high_entropy")
			break
		}
	}
	if !v.Allowed {
		return v
	}
	n := 0
	out := privIPv4.ReplaceAllStringFunc(text, func(string) string { n++; return "<lan-ip>" })
	out = macAddr.ReplaceAllStringFunc(out, func(string) string { n++; return "<mac>" })
	out = email.ReplaceAllStringFunc(out, func(string) string { n++; return "<email>" })
	v.Text, v.Redactions = out, n
	return v
}

func entropy(s string) float64 {
	var freq [256]int
	for i := 0; i < len(s); i++ {
		freq[s[i]]++
	}
	h := 0.0
	for _, c := range freq {
		if c > 0 {
			p := float64(c) / float64(len(s))
			h -= p * math.Log2(p)
		}
	}
	return h
}
