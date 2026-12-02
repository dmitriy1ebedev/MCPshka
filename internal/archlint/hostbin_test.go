package archlint

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// hostBinaryInTest matches a test that runs a host binary by absolute path.
// 02.12: TestOneshotRestartLoopRecovery passed on H96 and failed on the
// SourceCraft runner, which has no /usr/bin/true — an hour of conveyor lost.
var hostBinaryInTest = regexp.MustCompile(`exec\.Command(Context)?\([^)]*"/(usr/)?s?bin/`)

// hostBinaryAllowlist is a ratchet: these tests predate the rule (root labs,
// process supervision). Remove a line when the test stops depending on the
// host; never add one — model the command in-process instead.
var hostBinaryAllowlist = map[string]bool{
	"internal/unitbus/unitbus_test.go":                     true,
	"internal/mcpserver/forge_ci_test.go":                  true,
	"internal/dockerapi/dockerapi_test.go":                 true,
	"internal/runnerhub/agent_start_test.go":               true,
	"internal/rootbroker/lease_recovery_e2e_test.go":       true,
	"internal/rootbroker/diagtraffic/diagtraffic_test.go":  true,
	"internal/jobs/launch_test.go":                         true,
	"internal/jobs/priority_test.go":                       true,
	"internal/projectlease/root_sealed_retirement_test.go": true,
	"internal/gitprovider/push_test.go":                    true,
	"internal/executor/suite_output_test.go":               true,
	"internal/agents/output_test.go":                       true,
	"internal/statestore/exchange_timeout_test.go":         true,
}

func TestTestsDoNotRunHostBinaries(t *testing.T) {
	root := repoRoot(t)
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor", "node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !hostBinaryInTest.Match(raw) {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		seen[rel] = true
		if !hostBinaryAllowlist[rel] {
			t.Errorf("%s runs a host binary by absolute path: CI runners differ from H96 — model the command in the test", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for f := range hostBinaryAllowlist {
		if !seen[f] {
			t.Errorf("%s no longer runs host binaries: drop it from hostBinaryAllowlist", f)
		}
	}
}
