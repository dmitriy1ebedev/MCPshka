package executor

import (
	"context"
	"path/filepath"
	"strings"
)

const recipeTestPackage = "make:test"

// PrepareRecipeTest seals committed Make test inputs, never a host Make command.
// The returned permit still needs bounded broker launch and verified fencing.
func PrepareRecipeTest(ctx context.Context, bootstrapID, repo, commit string, timeoutSeconds ...int64) (Manifest, error) {
	timeout := int64(1800)
	if len(timeoutSeconds) > 1 {
		return Manifest{}, ErrHold
	}
	if len(timeoutSeconds) == 1 {
		timeout = timeoutSeconds[0]
	}
	if timeout < 1 || timeout > 1800 {
		return Manifest{}, ErrHold
	}
	return prepareSnapshotTest(ctx, bootstrapID, repo, commit, recipeTestPackage, "project-recipe-test-v1", "recipe-test-v1", []string{"make", "test"}, timeout)
}

func recipeTestPath(name string) bool {
	if filepath.Clean(name) != name || strings.Contains(name, "\\") || filepath.IsAbs(name) {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == ".git" || part == ".." {
			return false
		}
	}
	return name == "go.mod" || name == "go.sum" || name == "Makefile" || strings.HasPrefix(name, "cmd/") || strings.HasPrefix(name, "internal/") || strings.HasPrefix(name, "schemas/")
}
