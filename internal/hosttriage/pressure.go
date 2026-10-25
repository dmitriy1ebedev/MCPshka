package hosttriage

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

type PhaseGateCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // PASS, FAIL, MISSING, RUNNING (blocking); WARN, INFO
	Detail string `json:"detail"`
}

// Pressure limits match the DIAG/H96 policy: per logical CPU, not absolute.
const (
	gateMaxLoadPerCPU   = 1.5
	gateMinMemAvailable = 0.10
	gateMinDiskBytes    = 3 << 30
)

func Pressure() PhaseGateCheck {
	var reasons, facts []string
	if raw, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(raw)); len(f) > 0 {
			load, _ := strconv.ParseFloat(f[0], 64)
			per := load / float64(runtime.NumCPU())
			facts = append(facts, fmt.Sprintf("load1 %.2f / %d CPU = %.2f per CPU (limit %.1f)", load, runtime.NumCPU(), per, gateMaxLoadPerCPU))
			if per > gateMaxLoadPerCPU {
				reasons = append(reasons, "load per CPU")
			}
		}
	}
	if raw, err := os.ReadFile("/proc/meminfo"); err == nil {
		var total, avail float64
		for _, line := range strings.Split(string(raw), "\n") {
			f := strings.Fields(line)
			if len(f) >= 2 {
				v, _ := strconv.ParseFloat(f[1], 64)
				switch f[0] {
				case "MemTotal:":
					total = v
				case "MemAvailable:":
					avail = v
				}
			}
		}
		if total > 0 {
			facts = append(facts, fmt.Sprintf("memory available %.0f%% (limit %.0f%%)", 100*avail/total, 100*gateMinMemAvailable))
			if avail/total < gateMinMemAvailable {
				reasons = append(reasons, "memory")
			}
		}
	}
	var fs syscall.Statfs_t
	if syscall.Statfs("/", &fs) == nil {
		free := fs.Bavail * uint64(fs.Bsize)
		need := uint64(gateMinDiskBytes)
		if tenth := fs.Blocks * uint64(fs.Bsize) / 10; tenth > need {
			need = tenth
		}
		facts = append(facts, fmt.Sprintf("disk free %.1f GiB (need %.1f GiB)", float64(free)/(1<<30), float64(need)/(1<<30)))
		if free < need {
			reasons = append(reasons, "disk")
		}
	}
	c := PhaseGateCheck{Name: "host_pressure", Status: "PASS", Detail: strings.Join(facts, "; ")}
	if len(reasons) > 0 {
		// Momentary load never fails an accepted phase; it only defers new
		// heavy jobs (tests, builds, deploys) until the host calms down.
		c.Status, c.Detail = "WARN", "defer heavy jobs, over limit: "+strings.Join(reasons, ", ")+"; "+c.Detail
	}
	return c
}
