package jobs

import (
	"regexp"
	"strconv"
)

var skipPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(\d+) skipped`),        // pytest summary
	regexp.MustCompile(`OK \(skipped=(\d+)\)`), // unittest
	regexp.MustCompile(`(?m)^\s*--- SKIP: `),   // go test -v
}

// SkippedTests counts skipped tests in an output tail. A PASS that hid two
// skipped graph tests read as fully green (audit 07.12).
func SkippedTests(text string) int {
	for _, re := range skipPatterns[:2] {
		if m := re.FindStringSubmatch(text); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return len(skipPatterns[2].FindAllString(text, -1))
}

// SkippedInJob reads the job's output tails and counts skipped tests of a
// finished successful job; 0 otherwise.
func (m *Manager) SkippedInJob(s Snapshot) int {
	if s.Active() || s.ExitCode == nil || *s.ExitCode != 0 {
		return 0
	}
	text := ""
	for _, stream := range []string{"stdout", "stderr"} {
		if tail, err := m.Read(s.ID, stream, -4096, 4096); err == nil {
			text += tail.Text + "\n"
		}
	}
	return SkippedTests(text)
}
