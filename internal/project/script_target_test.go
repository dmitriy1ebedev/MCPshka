package project

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlanScriptTestsPythonFiles(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "tests"), 0o755)
	os.WriteFile(filepath.Join(root, "tests", "test_v85_export.py"), []byte("import unittest\n"), 0o644)
	plan, err := planScriptTests(root, []string{"tests/test_v85_export.py"}, "merge")
	if err != nil || plan.Kind != "python-unittest" || strings.Join(plan.Args, " ") != "-m unittest -k merge tests/test_v85_export.py" {
		t.Fatalf("unittest plan: %+v %v", plan, err)
	}
	os.WriteFile(filepath.Join(root, "pytest.ini"), []byte("[pytest]\n"), 0o644)
	plan, err = planScriptTests(root, []string{"./tests/test_v85_export.py"}, "")
	if err != nil || plan.Kind != "python-pytest" || strings.Join(plan.Args, " ") != "-m pytest -q tests/test_v85_export.py" {
		t.Fatalf("pytest plan: %+v %v", plan, err)
	}
	for _, bad := range []string{"../x.py", "/etc/x.py", "tests/missing.py", "tests/test_v85_export.sh"} {
		if _, err := planScriptTests(root, []string{bad}, ""); err == nil {
			t.Fatalf("%q accepted", bad)
		}
	}
}
