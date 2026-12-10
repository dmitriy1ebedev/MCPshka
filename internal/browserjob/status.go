package browserjob

import (
	"fmt"
	"strconv"
	"strings"

	"mcpshka/internal/browser"
	"mcpshka/internal/heavyqueue"
)

// Status flattens only observed facts about the exact browser unit.
// Missing cgroup metadata alone, or a populated cgroup, never proves completion.
type Status struct {
	State             string `json:"state"`
	ExitCode          *int   `json:"exit_code,omitempty"`
	ResourcesReleased bool   `json:"resources_released"`
}

func unitFor(id string) string   { return "mcpshka-browser-" + id + ".service" }
func cgroupFor(id string) string { return heavyqueue.HeavyCgroup + "/" + unitFor(id) }

func parseProperties(raw string) (map[string]string, error) {
	out := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		if line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || k == "" {
			return nil, fmt.Errorf("invalid browser unit property")
		}
		if _, exists := out[k]; exists {
			return nil, fmt.Errorf("duplicate browser unit property %q", k)
		}
		out[k] = v
	}
	return out, nil
}

func classifyStatus(id string, props map[string]string, populated bool) Status {
	unknown := Status{State: "unknown"}
	if props["LoadState"] != "loaded" || props["ControlGroup"] != cgroupFor(id) {
		return unknown
	}
	if populated || props["ActiveState"] == "activating" ||
		props["ActiveState"] == "deactivating" || props["SubState"] == "running" {
		return Status{State: "running"}
	}
	switch props["ActiveState"] {
	case "active":
		if props["SubState"] == "exited" && props["Result"] == "success" && props["ExecMainCode"] == "1" && props["ExecMainStatus"] == "0" {
			code := 0
			return Status{State: "done", ExitCode: &code, ResourcesReleased: true}
		}
	case "failed":
		if props["Result"] == "timeout" {
			return Status{State: "timed_out", ResourcesReleased: true}
		}
		if props["Result"] == "exit-code" && props["ExecMainCode"] == "1" {
			if code, err := strconv.Atoi(props["ExecMainStatus"]); err == nil && code > 0 && code <= 255 {
				return Status{State: "failed", ExitCode: &code, ResourcesReleased: true}
			}
		}
	}
	return unknown
}

// VerifyCgroup must succeed before a pinned worker reads its spec or starts
// Chromium. It accepts only the exact sibling unit that owns the run.
func VerifyCgroup(id, observed string) error {
	if !browser.ValidID(id) || strings.TrimSpace(observed) != "0::"+cgroupFor(id) {
		return fmt.Errorf("browser worker is outside its isolated service cgroup")
	}
	return nil
}
