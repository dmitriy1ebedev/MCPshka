package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type ProcessObservation struct {
	ObservedAt   time.Time `json:"observed_at"`
	Alive        bool      `json:"alive"`
	ProcessCount int       `json:"process_count"`
	LeaderState  string    `json:"leader_state,omitempty"`
	CPUTicks     uint64    `json:"cpu_ticks"`
	RSSBytes     uint64    `json:"rss_bytes"`
	ReadBytes    uint64    `json:"read_bytes"`
	WriteBytes   uint64    `json:"write_bytes"`
}

type procStat struct {
	pid      int
	pgrp     int
	state    string
	utime    uint64
	stime    uint64
	rssPages int64
}

func observeProcessGroup(pgid int) ProcessObservation {
	obs := ProcessObservation{ObservedAt: time.Now().UTC()}
	if pgid <= 0 {
		return obs
	}
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return obs
	}
	pageSize := int64(os.Getpagesize())
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "stat"))
		if err != nil {
			continue
		}
		st, err := parseProcStat(string(raw))
		if err != nil || st.pgrp != pgid {
			continue
		}
		obs.Alive = true
		obs.ProcessCount++
		if pid == pgid {
			obs.LeaderState = st.state
		}
		obs.CPUTicks += st.utime + st.stime
		if st.rssPages > 0 && pageSize > 0 {
			obs.RSSBytes += uint64(st.rssPages * pageSize)
		}
		readBytes, writeBytes := readProcIO(pid)
		obs.ReadBytes += readBytes
		obs.WriteBytes += writeBytes
	}
	return obs
}

func parseProcStat(raw string) (procStat, error) {
	open := strings.IndexByte(raw, '(')
	close := strings.LastIndexByte(raw, ')')
	if open <= 0 || close <= open {
		return procStat{}, errors.New("invalid proc stat")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(raw[:open]))
	if err != nil {
		return procStat{}, err
	}
	fields := strings.Fields(strings.TrimSpace(raw[close+1:]))
	if len(fields) < 22 {
		return procStat{}, errors.New("short proc stat")
	}
	pgrp, err := strconv.Atoi(fields[2])
	if err != nil {
		return procStat{}, err
	}
	utime, err := strconv.ParseUint(fields[11], 10, 64)
	if err != nil {
		return procStat{}, err
	}
	stime, err := strconv.ParseUint(fields[12], 10, 64)
	if err != nil {
		return procStat{}, err
	}
	rssPages, err := strconv.ParseInt(fields[21], 10, 64)
	if err != nil {
		return procStat{}, err
	}
	return procStat{
		pid:      pid,
		pgrp:     pgrp,
		state:    fields[0],
		utime:    utime,
		stime:    stime,
		rssPages: rssPages,
	}, nil
}

func readProcIO(pid int) (uint64, uint64) {
	raw, err := os.ReadFile(filepath.Join("/proc", strconv.Itoa(pid), "io"))
	if err != nil {
		return 0, 0
	}
	var readBytes, writeBytes uint64
	for _, line := range strings.Split(string(raw), "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSpace(value), 10, 64)
		if err != nil {
			continue
		}
		switch strings.TrimSpace(name) {
		case "read_bytes":
			readBytes = n
		case "write_bytes":
			writeBytes = n
		}
	}
	return readBytes, writeBytes
}
