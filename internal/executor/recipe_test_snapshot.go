package executor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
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

// AbandonRecipePreparation proves a recipe bootstrap can never yield a permit:
// its manifest is absent and its one-use claim is held, claimed here as a
// tombstone when the constructor never reached it. The caller must first prove
// that no constructor unit for this bootstrap is still running.
func AbandonRecipePreparation(bootstrapID, repo, commit string, timeoutSeconds int64) error {
	if os.Geteuid() != 0 || !idPattern.MatchString(bootstrapID) || !commitPattern.MatchString(commit) || filepath.Clean(repo) != repo || !strings.HasPrefix(repo, "/root/repos/") || timeoutSeconds < 1 || timeoutSeconds > 1800 {
		return ErrHold
	}
	p, _ := snapshotIdentity("project-recipe-test-v1", bootstrapID)
	manifest := filepath.Join(AuthorityRoot, p.PermitID+".manifest.json")
	if _, e := os.Lstat(manifest); !errors.Is(e, os.ErrNotExist) {
		return ErrHold
	}
	c, e := OpenAuthority()
	if e != nil {
		return e
	}
	return abandonRecipeClaim(c, bootstrapID, map[string]string{"permit_id": p.PermitID, "repo": repo, "commit": commit, "package": recipeTestPackage, "timeout_seconds": strconv.FormatInt(timeoutSeconds, 10)}, manifest)
}

func abandonRecipeClaim(c *Controller, bootstrapID string, fields map[string]string, manifest string) error {
	key := "executor/bootstrap/" + bootstrapID + ".json"
	tombstone := map[string]string{"abandoned": "true"}
	for k, v := range fields {
		tombstone[k] = v
	}
	raw, _ := json.Marshal(tombstone)
	ok, e := c.db.PutIfAbsent(key, raw)
	if e != nil || ok {
		return e
	}
	if raw, e = c.db.Get(key); e != nil {
		return e
	}
	var claim map[string]string
	if json.Unmarshal(raw, &claim) != nil {
		return ErrHold
	}
	delete(claim, "abandoned")
	if len(claim) != len(fields) {
		return ErrHold
	}
	for k, v := range fields {
		if claim[k] != v {
			return ErrHold
		}
	}
	// A claimed constructor that sealed its manifest meanwhile owns a permit.
	if _, e := os.Lstat(manifest); !errors.Is(e, os.ErrNotExist) {
		return ErrHold
	}
	return nil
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
