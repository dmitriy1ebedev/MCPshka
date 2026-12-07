package project

import (
	"fmt"
	"path/filepath"
	"strings"
)

// planScriptTests runs chosen Python test files of a project without go.mod:
// project_test packages=["tests/test_v85_export.py"] answered «package must
// be module-relative» (audit 07.12, A-11), so a 1 s check waited for the
// whole profile. Files stay inside the root; run filters by test name (-k).
func planScriptTests(root string, files []string, run string) (TestPlan, error) {
	for _, f := range files {
		clean := filepath.Clean(strings.TrimPrefix(f, "./"))
		if len(f) > 512 || filepath.IsAbs(clean) || clean == "." || strings.HasPrefix(clean, "..") || !strings.HasSuffix(clean, ".py") {
			return TestPlan{}, fmt.Errorf("test file must be a .py path inside the project: %q", f)
		}
		resolved, err := filepath.EvalSymlinks(filepath.Join(root, clean))
		if err != nil {
			return TestPlan{}, fmt.Errorf("test file %q: %w", f, err)
		}
		if rel, err := filepath.Rel(root, resolved); err != nil || strings.HasPrefix(rel, "..") {
			return TestPlan{}, fmt.Errorf("test file escapes the project: %q", f)
		}
	}
	cleaned := make([]string, len(files))
	for i, f := range files {
		cleaned[i] = filepath.Clean(strings.TrimPrefix(f, "./"))
	}
	if pythonPytestProject(root) {
		args := append([]string{"-m", "pytest", "-q"}, cleaned...)
		if run != "" {
			args = append(args, "-k", run)
		}
		return TestPlan{Root: root, Kind: "python-pytest", Command: "python3", Args: args, Reason: "explicit Python test files (pytest)"}, nil
	}
	args := []string{"-m", "unittest"}
	if run != "" {
		args = append(args, "-k", run)
	}
	return TestPlan{Root: root, Kind: "python-unittest", Command: "python3", Args: append(args, cleaned...), Reason: "explicit Python test files (unittest)"}, nil
}
