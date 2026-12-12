// Package versionbump reads and bumps the compiled MCPshka release identity.
package versionbump

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Current is the MCPshka release identity. Never read a root VERSION file.
const Current = "0.27.17"

const SourcePath = "internal/versionbump/version.go"
const bootstrapControllerPath = "internal/mcpserver/server.go"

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

// Read parses the release declaration in the pinned source tree.
func Read(read func(string) ([]byte, error)) (Version, error) {
	raw, err := read(SourcePath)
	if err != nil {
		return Version{}, err
	}
	return readSource(raw)
}

func readSource(raw []byte) (Version, error) {
	file, err := parser.ParseFile(token.NewFileSet(), SourcePath, raw, 0)
	if err != nil || file.Name.Name != "versionbump" {
		return Version{}, fmt.Errorf("invalid release declaration in %s", SourcePath)
	}
	var current *ast.BasicLit
	for _, decl := range file.Decls {
		group, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range group.Specs {
			value, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for _, name := range value.Names {
				if name.Name != "Current" {
					continue
				}
				if current != nil || group.Tok != token.CONST || len(value.Names) != 1 || len(value.Values) != 1 {
					return Version{}, fmt.Errorf("release Current must be one explicit constant in %s", SourcePath)
				}
				current, ok = value.Values[0].(*ast.BasicLit)
				if !ok || current.Kind != token.STRING {
					return Version{}, fmt.Errorf("release Current must be a string literal in %s", SourcePath)
				}
			}
		}
	}
	if current == nil {
		return Version{}, fmt.Errorf("release Current missing in %s", SourcePath)
	}
	s, err := strconv.Unquote(current.Value)
	if err != nil {
		return Version{}, err
	}
	return Parse(s)
}

// PlanFrom verifies the canonical declaration before editing immutable source.
func PlanFrom(read func(string) ([]byte, error), from, to Version) ([]Edit, error) {
	for _, v := range []Version{from, to} {
		if _, err := Parse(v.String()); err != nil {
			return nil, err
		}
	}
	if from == to {
		return nil, fmt.Errorf("release version is already %s", to)
	}
	raw, err := read(SourcePath)
	if err != nil {
		return nil, err
	}
	pinned, err := readSource(raw)
	if err != nil || pinned != from {
		return nil, fmt.Errorf("%s does not pin %s", SourcePath, from)
	}
	old, next := "const Current = "+strconv.Quote(from.String()), "const Current = "+strconv.Quote(to.String())
	if strings.Count(string(raw), "\n"+old+"\n") != 1 {
		return nil, fmt.Errorf("%s does not use the canonical release declaration", SourcePath)
	}
	updated := []byte(strings.Replace(string(raw), "\n"+old+"\n", "\n"+next+"\n", 1))
	if v, err := readSource(updated); err != nil || v != to {
		return nil, fmt.Errorf("rewritten release declaration does not pin %s", to)
	}
	edits := []Edit{{SourcePath, raw, updated}}

	// The installed 0.27.13 broker requires a real controller literal to
	// admit 0.27.14. The first bump from 0.27.14 removes that bridge; from then
	// on only the shared Current declaration is edited by a version bump.
	server, err := read(bootstrapControllerPath)
	if err != nil {
		return nil, err
	}
	const controllerAlias = "\nconst Version = versionbump.Current\n"
	if !strings.Contains(string(server), controllerAlias) {
		old := "\nconst Version = " + strconv.Quote(from.String()) + "\n"
		if from.String() != "0.27.14" || strings.Count(string(server), old) != 1 {
			return nil, fmt.Errorf("controller does not use the canonical release identity")
		}
		updated := strings.Replace(string(server), old, controllerAlias, 1)
		const sourceImport = "\n\t\"mcpshka/internal/versionbump\"\n"
		if !strings.Contains(updated, sourceImport) {
			const importGroup = "\nimport (\n"
			if strings.Count(updated, importGroup) != 1 {
				return nil, fmt.Errorf("controller import group is not unique")
			}
			updated = strings.Replace(updated, importGroup, "\nimport ("+sourceImport, 1)
		}
		edits = append(edits, Edit{bootstrapControllerPath, server, []byte(updated)})
	}
	return append(edits, badgeEdits(read, from, to)...), nil
}
