package hosttriage

import (
	"fmt"
	"mcpshka/internal/hostload"
	"os"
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
	gateMinMemAvailable = 0.10
	gateMinDiskBytes    = 3 << 30
)

func Pressure() PhaseGateCheck {
	var reasons, facts []string
	r := hostload.Read()
	facts = append(facts, r.String())
	if r.Busy {
		reasons = append(reasons, "CPU")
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
