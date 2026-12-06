package jobs

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type retainedJob struct {
	id       string
	finished time.Time
	bytes    int64
	info     os.FileInfo
}

func (m *Manager) retentionPlan(ids []string, refs map[string]bool, cutoff time.Time, limit int64) ([]string, map[string]os.FileInfo, error) {
	m.mu.RLock()
	if m.leaseGuard == nil {
		m.mu.RUnlock()
		return nil, nil, errors.New("project lease authority not configured")
	}
	var candidates []retainedJob
	for _, id := range ids {
		j := m.jobs[id]
		if j == nil || refs[id] || strings.HasPrefix(id, "workflow-") || !isSafeGCName(id) ||
			(j.External != nil && !j.ResourcesReleased) || (m.leaseGuard(j.Workdir, "") != nil && !vanishedUnreferenced(j, refs)) {
			continue
		}
		candidates = append(candidates, retainedJob{id: id, finished: j.FinishedAt})
	}
	m.mu.RUnlock()

	var total int64
	var scanErr error
	measured := candidates[:0]
	for _, j := range candidates {
		path := filepath.Join(m.root, j.id)
		info, err := os.Lstat(path)
		if err == nil {
			j.bytes, err = gcTreeBytes(path, info, 0)
		}
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				scanErr = err
			}
			continue
		}
		j.info = info
		total += j.bytes
		measured = append(measured, j)
	}
	sort.Slice(measured, func(i, j int) bool {
		if measured[i].finished.Equal(measured[j].finished) {
			return measured[i].id < measured[j].id
		}
		return measured[i].finished.Before(measured[j].finished)
	})
	var doomed []string
	info := make(map[string]os.FileInfo)
	for _, j := range measured {
		if j.finished.After(cutoff) && total <= limit {
			break
		}
		doomed = append(doomed, j.id)
		info[j.id] = j.info
		total -= j.bytes
	}
	return doomed, info, scanErr
}
