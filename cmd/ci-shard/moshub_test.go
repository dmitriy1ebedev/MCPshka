package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestMosHubRaceReport(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.MkdirAll(filepath.Dir(defaultPlan), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(defaultPlan, []byte(`{"sites":{"github":{"suites":["race"]},"moshub":{"suites":["race"]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	const runner = "#!/bin/sh\nif [ \"$1\" = list ]; then\n  [ \"$LIST_FAIL\" != yes ] || exit 1\n  printf 'm/internal/a\\nm/internal/b\\n'\n  exit 0\nfi\nprintf '%s' \"$*\" > args\nif [ \"$TEST_CODE\" = 124 ]; then exec /bin/sleep 30; fi\nexit \"$TEST_CODE\"\n"
	if err := os.WriteFile("go", []byte(runner), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, sites, testCode, listFail string
		code                            int
		runs                            bool
	}{
		{"success", "moshub", "0", "", 0, true}, {"failure", "moshub", "1", "", 1, true}, {"timeout", "moshub", "124", "", 124, true},
		{"empty", "github", "0", "", 0, false}, {"planner failure", "github,moshub", "0", "yes", 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("TEST_CODE", tc.testCode)
			t.Setenv("LIST_FAIL", tc.listFail)
			out := t.TempDir()
			t.Chdir(dir)
			if err := os.Remove("args"); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			ctx := context.Background()
			if tc.code == 124 {
				limited, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
				defer cancel()
				ctx = limited
			}
			code, err := mosChecks(ctx, "source", "tree", out, tc.sites)
			if err != nil || (code != 0) != (tc.code != 0) {
				t.Fatal(code, err)
			}
			raw, err := os.ReadFile(filepath.Join(out, "summary.json"))
			if err != nil {
				t.Fatal(err)
			}
			var report struct {
				Schema     string
				Source     string `json:"source_sha"`
				Tree       string
				Packages   []string
				Codes      []int `json:"exit_codes"`
				Authorized bool  `json:"deploy_authorized"`
			}
			if err := json.Unmarshal(raw, &report); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(report.Codes, []int{tc.code}) || report.Schema != "mcpshka.cloud-results/v1" || report.Source != "source" || report.Tree != "tree" || report.Authorized {
				t.Fatal(string(raw))
			}
			args, err := os.ReadFile("args")
			if tc.runs {
				if err != nil || string(args) != "test -race -count=1 -p 2 ./internal/a ./internal/b" || !slices.Equal(report.Packages, []string{"./internal/a", "./internal/b"}) {
					t.Fatal(string(args), err, string(raw))
				}
			} else if !os.IsNotExist(err) || report.Packages == nil || len(report.Packages) != 0 {
				t.Fatal(string(args), err, string(raw))
			}
		})
	}
}
