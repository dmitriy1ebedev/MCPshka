package memory

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

type Nudges struct {
	Nudges    int
	Chunks    int
	Truncated bool
}

var nudge = regexp.MustCompile(`(?i)^\s*(продолжай(те)?|дальше|не останавливайся|почему (ты )?остановил(ся|ась)|continue|keep going|don.t stop|why did you stop)([[:space:][:punct:]]|$)`)

// MeasureNudges reads the original imported inbox chunks, including distilled
// ones. Old chunks have one timestamp and no independent project label.
// Times compare through julianday: RFC3339Nano strings ("…00.5Z" < "…00Z") do not.
func MeasureNudges(ctx context.Context, dir, project string, since, until time.Time) (Nudges, error) {
	var out Nudges
	if dir == "" {
		return out, nil
	}
	s := Store{file: filepath.Join(dir, "memory.db")}
	if _, err := os.Stat(s.file); err != nil {
		return out, err
	}
	rows, err := s.exec(ctx, "SELECT name FROM sqlite_master WHERE type='table' AND name='mem_inbox';")
	if err != nil || len(rows) == 0 {
		return out, err
	}
	scope := ""
	if project != "" {
		scope = " AND id IN (SELECT source FROM mem WHERE project IN (" + lit(project) + "," + lit(filepath.Base(project)) + ") AND origin='own')"
	}
	const limit = 1000
	rows, err = s.exec(ctx, "SELECT text FROM mem_inbox WHERE file LIKE 'session:%' AND julianday(at) >= julianday("+litTime(&since)+") AND julianday(at) < julianday("+litTime(&until)+")"+scope+fmt.Sprintf(" ORDER BY at DESC,id LIMIT %d;", limit+1))
	if err != nil {
		return out, err
	}
	out.Chunks, out.Truncated = min(len(rows), limit), len(rows) > limit
	for _, row := range rows[:out.Chunks] {
		for _, line := range strings.Split(str(row, "text"), "\n") {
			if message, ok := strings.CutPrefix(line, "owner: "); ok && nudge.MatchString(message) {
				out.Nudges++
			}
		}
	}
	return out, nil
}
