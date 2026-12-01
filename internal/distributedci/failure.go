package distributedci

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"mcpshka/internal/systemdsvc"
)

const FailureLimit = 2048

var failedGoPackage = regexp.MustCompile(`(?m)^FAIL[ \t]+(mcpshka/[a-zA-Z0-9_/-]+)([ \t\r\n]|$)`)

// FailedGoPackages returns package names from the Go test package summaries.
func FailedGoPackages(output string) []string {
	var packages []string
	for _, match := range failedGoPackage.FindAllStringSubmatch(output, -1) {
		if !slices.Contains(packages, match[1]) {
			packages = append(packages, match[1])
		}
	}
	return packages
}

// LogFailure reads only a complete marked block. Providers may prefix each line
// with a timestamp. The excerpt is untrusted diagnostic data.
func LogFailure(raw string) string {
	var excerpt strings.Builder
	active := false
	for line := range strings.SplitSeq(raw, "\n") {
		if stamp, rest, ok := strings.Cut(line, " "); ok {
			if _, err := time.Parse(time.RFC3339Nano, stamp); err == nil {
				line = rest
			}
		}
		switch strings.TrimSpace(line) {
		case "MCPSHKA_SHARD_FAILURE begin":
			excerpt.Reset()
			active = true
		case "MCPSHKA_SHARD_FAILURE end":
			if active {
				return boundFailure(strings.TrimSpace(excerpt.String()), FailureLimit)
			}
		default:
			if active && excerpt.Len() < 4*FailureLimit {
				line = boundFailure(line, 4*FailureLimit-excerpt.Len())
				excerpt.WriteString(line)
				excerpt.WriteByte('\n')
			}
		}
	}
	return ""
}

func boundFailure(s string, limit int) string {
	if len(s) > limit {
		end := limit
		for end > 0 && !utf8.RuneStart(s[end]) {
			end--
		}
		return s[:end]
	}
	return s
}

func FailureExcerpt(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) || r == '\n' || r == '\t' {
			return r
		}
		return -1
	}, s)
	return boundFailure(strings.TrimSpace(systemdsvc.RedactLine(s)), FailureLimit)
}

func FailureLine(s string) string {
	return FailureExcerpt(strings.Join(strings.Fields(s), " "))
}

func (o Observation) FailureDetail() string {
	return FailureLine(fmt.Sprintf("shard %d on %s (%s): %s", o.Shard, o.Provider, strings.Join(o.FailedPackages, ", "), o.Failure))
}
