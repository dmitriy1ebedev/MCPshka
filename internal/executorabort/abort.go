// Package executorabort stops the sealed tests of one commit (30.11: a
// cancelled release left its H96 module test running 40 min, and it held
// the heavy queue in front of the distributed publish).
package executorabort

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

var hex32 = regexp.MustCompile(`^[0-9a-f]{32}$`)
var hex40 = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Dirs are swapped by tests.
var (
	ProcDir     = "/proc"
	ManifestDir = "/var/lib/mcpshka-executor"
	stop        = func(ctx context.Context, unit string) error {
		return exec.CommandContext(ctx, "/usr/bin/systemctl", "stop", unit).Run()
	}
)

// Commit stops every running executor worker whose sealed manifest tests
// commit and returns the stopped units. Builds and other commits stay.
func Commit(ctx context.Context, commit string) ([]string, error) {
	if !hex40.MatchString(commit) {
		return nil, os.ErrInvalid
	}
	entries, err := os.ReadDir(ProcDir)
	if err != nil {
		return nil, err
	}
	var stopped []string
	seen := map[string]bool{}
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(ProcDir, e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		argv := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if len(argv) != 4 || filepath.Base(argv[0]) != "mcpshka-broker" || argv[1] != "executor-worker" || !hex32.MatchString(argv[2]) || !hex32.MatchString(argv[3]) || seen[argv[3]] {
			continue
		}
		var m struct {
			Purpose string `json:"purpose"`
			Source  struct {
				Commit string `json:"commit"`
			} `json:"source"`
		}
		mraw, err := os.ReadFile(filepath.Join(ManifestDir, argv[2]+".manifest.json"))
		if err != nil || json.Unmarshal(mraw, &m) != nil || m.Source.Commit != commit || !strings.Contains(m.Purpose, "test") {
			continue
		}
		seen[argv[3]] = true
		unit := "mcpshka-executor-" + argv[3] + ".service"
		if err := stop(ctx, unit); err != nil {
			return stopped, err
		}
		stopped = append(stopped, unit)
	}
	return stopped, nil
}

// Admin is the broker op "abort-tests SESSION OWNER COMMIT"; lock checks the
// Face ID window and holds it while the tests stop.
func Admin(ctx context.Context, args []string, lock func() (io.Closer, error)) ([]byte, error) {
	l, err := lock()
	if err != nil || len(args) != 4 {
		return nil, errors.Join(err, errors.New("abort-tests SESSION OWNER COMMIT"))
	}
	defer l.Close()
	units, err := Commit(ctx, args[3])
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"stopped": units})
}
