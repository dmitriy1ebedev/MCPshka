package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"mcpshka/internal/browser"
	"mcpshka/internal/browserjob"
)

// browser-run SPEC_FILE: the spec file (written by browser_run, 0600) is
// removed once read, since imported cookies are secrets.
func runBrowser(args []string) {
	if len(args) != 1 && len(args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: mcpshka browser-run <spec.json> [sha256]")
		os.Exit(2)
	}
	// Only browser_run writes specs there (outside every fs_write root), so
	// its Face ID check for click/type cannot be bypassed via exec_start.
	if filepath.Dir(filepath.Clean(args[0])) != filepath.Join(browser.StateDir, "specs") {
		fmt.Fprintln(os.Stderr, "spec must come from browser_run")
		os.Exit(2)
	}
	var raw []byte
	var err error
	if len(args) == 2 {
		var group []byte
		group, err = os.ReadFile("/proc/self/cgroup")
		if err == nil {
			id := strings.TrimSuffix(filepath.Base(args[0]), ".json")
			err = browserjob.VerifyCgroup(id, string(group))
		}
		if err == nil {
			raw, err = browserjob.ReadPinnedSpec(args[0], args[1])
		}
	} else {
		raw, err = os.ReadFile(args[0])
		_ = os.Remove(args[0])
	}
	var spec browser.Spec
	if err == nil {
		err = json.Unmarshal(raw, &spec)
	}
	if err == nil && len(args) == 2 {
		if !browser.ValidID(spec.ID) || filepath.Base(args[0]) != spec.ID+".json" {
			err = fmt.Errorf("pinned browser spec has wrong run identity")
		} else {
			err = os.Remove(args[0])
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, spec.ProcessTimeout())
	defer cancel()
	res := browser.Run(ctx, spec)
	if len(args) == 2 {
		if err := browserjob.WriteResult(spec.ID, args[1], res); err != nil {
			fmt.Fprintln(os.Stderr, "cannot publish isolated browser result")
			os.Exit(1)
		}
	} else {
		_ = json.NewEncoder(os.Stdout).Encode(res)
	}
	if res.State == "blocked" {
		os.Exit(3) // the browser could not run: not an application failure
	}
	if res.State != "done" {
		os.Exit(1)
	}
}
