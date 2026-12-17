package gomodcache

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

var goProcesses = map[string]bool{
	"go": true, "compile": true, "link": true, "vet": true, "asm": true, "cgo": true,
}

// ActiveGoProcess reports a running toolchain or a failed process inventory.
func ActiveGoProcess(proc string) string {
	entries, err := os.ReadDir(proc)
	if err != nil {
		return "proc unavailable"
	}
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		comm, err := os.ReadFile(filepath.Join(proc, entry.Name(), "comm"))
		if err != nil {
			continue
		}
		if name := strings.TrimSpace(string(comm)); goProcesses[name] {
			return name
		}
	}
	return ""
}

// LegacyJobRoots are retired caches under the native jobs' home.
func LegacyJobRoots() []string {
	return []string{JobHome + "/.cache/go-mod", JobHome + "/gomod-lane"}
}
