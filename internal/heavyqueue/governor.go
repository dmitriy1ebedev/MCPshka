package heavyqueue

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Production first: a heavy task waits (WAITING_RESOURCE, never FAIL) while
// memory or disk is low or a media stream is playing. A stream is measured by
// what the host sends, not by open sockets: go2rtc and the TV keep idle
// connections for hours.
var (
	MinMemAvailable int64 = 300 << 20
	MinDiskFree     int64 = 3 << 30
	MaxStreamTx     int64 = 1500 << 10 // bytes/s on the uplink

	memInfo   = "/proc/meminfo"
	diskPath  = "/var/lib"
	txCounter = "/sys/class/net/eth0/statistics/tx_bytes"

	txMu   sync.Mutex
	txLast struct {
		bytes int64
		at    time.Time
	}
)

func resourcesReady(now time.Time) (bool, string) {
	if ok, why := homeReady(now); !ok {
		return false, why
	}
	if avail := memAvailable(); avail >= 0 && avail < MinMemAvailable {
		return false, fmt.Sprintf("low memory: %d MiB available (WAITING_RESOURCE)", avail>>20)
	}
	var st syscall.Statfs_t
	if syscall.Statfs(diskPath, &st) == nil {
		if free := int64(st.Bavail) * st.Bsize; free < MinDiskFree {
			return false, fmt.Sprintf("low disk: %d MiB free on %s (WAITING_RESOURCE)", free>>20, diskPath)
		}
	}
	if rate := txRate(now); rate > MaxStreamTx {
		return false, fmt.Sprintf("media stream active: uplink %d KiB/s (WAITING_RESOURCE)", rate>>10)
	}
	return true, ""
}

// HomeStatusFile is written each minute by the broker's homeguard; a fresh
// "degraded" holds new heavy work until Zigbee/MQTT recover (BUG-20261109-1).
// A missing, unreadable or stale file never blocks.
var HomeStatusFile = "/run/mcpshka-broker/home.json"

// HomeReady is the broker's last home probe (host_triage shows it).
func HomeReady() (bool, string) { return homeReady(time.Now()) }

func homeReady(now time.Time) (bool, string) {
	raw, err := os.ReadFile(HomeStatusFile)
	if err != nil {
		return true, ""
	}
	var st struct {
		State, Reason string
		At            time.Time
	}
	if json.Unmarshal(raw, &st) != nil || st.State != "degraded" || now.Sub(st.At) > 3*time.Minute {
		return true, ""
	}
	return false, "home degraded: " + st.Reason + " (WAITING_RESOURCE)"
}

func memAvailable() int64 {
	raw, err := os.ReadFile(memInfo)
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(line, "MemAvailable:"); ok {
			if f := strings.Fields(v); len(f) > 0 {
				kb, _ := strconv.ParseInt(f[0], 10, 64)
				return kb << 10
			}
		}
	}
	return -1
}

// txRate is the uplink rate since the previous poll (0 until two samples
// 1..60 s apart exist).
func txRate(now time.Time) int64 {
	raw, err := os.ReadFile(txCounter)
	if err != nil {
		return 0
	}
	cur, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0
	}
	txMu.Lock()
	defer txMu.Unlock()
	prev, at := txLast.bytes, txLast.at
	txLast.bytes, txLast.at = cur, now
	gap := now.Sub(at)
	if at.IsZero() || gap < time.Second || gap > time.Minute || cur < prev {
		return 0
	}
	return (cur - prev) * int64(time.Second) / int64(gap)
}
