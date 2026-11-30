package offbox

import (
	"strings"
	"time"

	"mcpshka/internal/runnerhub"
)

const capacityUnavailable = "CI_CAPACITY_UNAVAILABLE"

func capacityRefused(reason string) bool {
	return reason == capacityUnavailable || strings.HasSuffix(reason, ": "+capacityUnavailable)
}

func (d *Driver) capacityFallback(id string, local Local, use map[string]runnerhub.SiteUse, now time.Time) bool {
	if local == nil || len(Sites) == 0 {
		return false
	}
	for _, site := range Sites {
		last := use[site]
		if !capacityRefused(last.LastError) || now.Sub(last.LastWake) >= d.FailCool {
			return false
		}
	}
	ok, err := d.Hub.GiveUp(id, "all CI wakes returned "+capacityUnavailable+"; H96 runs it")
	if err != nil || !ok {
		return false
	}
	d.fallback(id, local)
	return true
}
