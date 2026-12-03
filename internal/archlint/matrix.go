package archlint

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// The cap matrix (03.12, owner): every capped package and every file near its
// cap with the room left. project_commit and the git pre-commit hook check it
// on each commit, so a cap stops a change long before integration_ship.

// MatrixWarn: a file is listed once it uses this share of its cap.
const MatrixWarn = 0.9

// Row is one line of the matrix: Left < 0 is a violation.
type Row struct {
	Name  string `json:"name"`
	Lines int    `json:"lines"`
	Cap   int    `json:"cap"`
	Left  int    `json:"left"`
}

// Matrix lists the capped packages and the files near their cap, tightest
// first.
func Matrix(counts map[string]int) []Row {
	totals := map[string]int{}
	var rows []Row
	for name, n := range counts {
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		totals[path.Dir(name)] += n
		if limit := FileLimit(name); float64(n) >= MatrixWarn*float64(limit) {
			rows = append(rows, Row{name, n, limit, limit - n})
		}
	}
	for name, limit := range packageLines {
		rows = append(rows, Row{name, totals[name], limit, limit - totals[name]})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Left != rows[j].Left {
			return rows[i].Left < rows[j].Left
		}
		return rows[i].Name < rows[j].Name
	})
	return rows
}

// CountTree counts the lines of the Go sources under internal/ and cmd/ of a
// working tree, by repository-relative name (as the integration preflight
// counts a Git tree).
func CountTree(root string) (map[string]int, error) {
	counts := map[string]int{}
	for _, top := range []string{"internal", "cmd"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			counts[filepath.ToSlash(rel)] = bytes.Count(b, []byte("\n"))
			return err
		})
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return counts, nil
}

// CheckTree is the commit-time gate: the cap violations of an MCPshka working
// tree; nil for other repositories.
func CheckTree(root string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(root, "internal", "archlint", "limits.go")); err != nil {
		return nil, nil
	}
	counts, err := CountTree(root)
	if err != nil {
		return nil, err
	}
	return Growth(counts), nil
}
