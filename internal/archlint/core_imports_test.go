package archlint

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCoreDoesNotImportOptionalServices(t *testing.T) {
	// Existing imports are a ceiling. Remove the entry when its import goes away.
	exceptions := map[string]bool{
		"gitcontrol/control.go:forgeci":            false,
		"projectctx/context.go:roadmapscan":        false,
		"projectctx/context.go:roadmapstyle":       false,
		"projectctx/context.go:workflow":           false,
		"tools/projectops/offbox_route.go:forgeci": false,
		"tools/projectops/project.go:forgeci":      false,
	}
	root := filepath.Join(repoRoot(t), "internal")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		family, rest, _ := strings.Cut(filepath.ToSlash(rel), "/")
		switch family {
		case "tools":
			tool, _, _ := strings.Cut(rest, "/")
			switch tool {
			case "fstools", "execroute", "jobtools", "jobgc", "processtools", "gitclone", "gitunlock", "projectops":
			default:
				return nil
			}
		case "filesystem", "jobs", "executor", "executorabort":
		default:
			if !strings.HasPrefix(family, "git") && !strings.HasPrefix(family, "project") {
				return nil
			}
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, imp := range file.Imports {
			importPath, err := strconv.Unquote(imp.Path.Value)
			if err != nil {
				return err
			}
			target, local := strings.CutPrefix(importPath, "mcpshka/internal/")
			if !local {
				continue
			}
			family, rest, _ := strings.Cut(target, "/")
			if family == "tools" {
				family, _, _ = strings.Cut(rest, "/")
			}
			switch family {
			case "memory", "memorytools", "forge", "forgeci", "forgeops", "toolforge", "mission", "roadmap", "roadmapitem", "roadmapnext", "roadmaprun", "roadmapscan", "roadmapstyle", "workflow":
				key := filepath.ToSlash(rel) + ":" + target
				if _, ok := exceptions[key]; !ok {
					t.Errorf("%s imports optional service %s", rel, target)
				} else {
					exceptions[key] = true
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key, used := range exceptions {
		if !used {
			t.Errorf("remove obsolete core import exception %s", key)
		}
	}
}
