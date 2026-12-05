// Package sqlitecli identifies the SQLite executable shared by the state stores.
package sqlitecli

import (
	"go/version"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

const TestPathEnv = "MCPSHKA_TEST_SQLITE3"

func Path() string {
	// The runner can supply its probed binary to tests. Service and broker
	// processes must continue to use the fixed system executable.
	if testing.Testing() {
		if p := os.Getenv(TestPathEnv); filepath.IsAbs(p) {
			return p
		}
	}
	return "/usr/bin/sqlite3"
}

var versionNumber = regexp.MustCompile(`^[0-9]+\.[0-9]+\.[0-9]+$`)

func Supported(v string) bool {
	return versionNumber.MatchString(v) && version.IsValid("go"+v) && version.Compare("go"+v, "go3.46.0") >= 0
}
