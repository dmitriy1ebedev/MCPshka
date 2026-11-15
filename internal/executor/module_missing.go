package executor

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
)

// MissingModules lists go.sum modules whose source (a zip hash line, not
// only /go.mod) is absent from the trusted cache. A sealed snapshot copies
// only what is there; anything listed here fails inside the offline sandbox
// with a misleading read-only error (MCP-197), so the broker warms it first.
func MissingModules(goSum []byte, cacheRoot string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(goSum))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 0 {
			continue
		}
		if len(f) != 3 || !strings.HasPrefix(f[2], "h1:") {
			return nil, ErrHold
		}
		if strings.HasSuffix(f[1], "/go.mod") {
			continue
		}
		if !modulePathPattern.MatchString(strings.ToLower(f[0])) || strings.Contains(f[0], "..") || !moduleVersionPattern.MatchString(f[1]) {
			return nil, ErrHold
		}
		ref := f[0] + "@" + f[1]
		if seen[ref] {
			continue
		}
		seen[ref] = true
		if _, err := os.Stat(filepath.Join(cacheRoot, escapeModulePath(f[0])+"@"+f[1])); err != nil {
			out = append(out, ref)
		}
	}
	return out, sc.Err()
}
