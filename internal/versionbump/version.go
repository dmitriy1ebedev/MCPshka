// Package versionbump computes and prepares changes to the three release pins.
package versionbump

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var canonical = regexp.MustCompile(`^0\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,5})$`)

type Version struct {
	Minor int
	Patch int
}

func Parse(s string) (Version, error) {
	m := canonical.FindStringSubmatch(s)
	if m == nil {
		return Version{}, fmt.Errorf("invalid release version %q", s)
	}
	minor, _ := strconv.Atoi(m[1])
	patch, _ := strconv.Atoi(m[2])
	return Version{minor, patch}, nil
}

func (v Version) String() string { return fmt.Sprintf("0.%d.%d", v.Minor, v.Patch) }
func (v Version) Train() Version { return Version{Minor: v.Minor} }

func (v Version) PreviousCard() (Version, bool) {
	if v.Patch == 0 {
		return Version{}, false
	}
	return Version{v.Minor, v.Patch - 1}, true
}

func (v Version) NextCard() (Version, error) {
	if v.Patch == 999999 {
		return Version{}, fmt.Errorf("card version exhausted for train %s", v.Train())
	}
	return Version{v.Minor, v.Patch + 1}, nil
}

type Edit struct {
	Path          string
	Before, After []byte
}

// Plan verifies all pins before giving the caller any changes. The caller
// applies the edits under the project lease and commits exactly these paths.
func Plan(root string, from, to Version) ([]Edit, error) {
	return PlanFrom(func(path string) ([]byte, error) { return os.ReadFile(filepath.Join(root, path)) }, from, to)
}

// PlanFrom verifies version pins read from an immutable source.
func PlanFrom(read func(string) ([]byte, error), from, to Version) ([]Edit, error) {
	for _, v := range []Version{from, to} {
		if _, err := Parse(v.String()); err != nil {
			return nil, err
		}
	}
	if from == to {
		return nil, fmt.Errorf("release version is already %s", to)
	}
	var edits []Edit
	for _, pin := range []struct{ path, prefix string }{
		{"VERSION", ""},
		{"internal/mcpserver/server.go", "const Version = "},
		{"internal/rootbroker/health.go", "const BrokerVersion = "},
	} {
		raw, err := read(pin.path)
		if err != nil {
			return nil, err
		}
		old, next := from.String(), to.String()
		if pin.prefix != "" {
			old, next = pin.prefix+strconv.Quote(old), pin.prefix+strconv.Quote(next)
		}
		lines := strings.Split(string(raw), "\n")
		matches := 0
		for i, line := range lines {
			if line == old {
				lines[i], matches = next, matches+1
			}
		}
		if matches != 1 || pin.prefix == "" && strings.TrimSpace(string(raw)) != old {
			return nil, fmt.Errorf("%s does not pin %s exactly once", pin.path, from)
		}
		edits = append(edits, Edit{pin.path, raw, []byte(strings.Join(lines, "\n"))})
	}
	return append(edits, badgeEdits(read, from, to)...), nil
}
