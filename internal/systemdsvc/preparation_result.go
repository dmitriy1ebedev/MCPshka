package systemdsvc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// PreparationResult preserves a terminal result in the private authority
// directory before allowing systemd to unload the failed unit.
type PreparationResult struct {
	Dir, Unit string
}

func (r PreparationResult) path() (string, error) {
	if !adminUnitName.MatchString(r.Unit + ".service") {
		return "", errors.New("invalid preparation unit")
	}
	info, err := os.Lstat(r.Dir)
	if err != nil {
		return "", err
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Geteuid() ||
		!info.IsDir() || info.Mode().Perm() != 0700 {
		uid := -1
		if ok {
			uid = int(st.Uid)
		}
		return "", fmt.Errorf("unsafe preparation result directory (mode %v uid %d, want drwx------ uid %d)", info.Mode(), uid, os.Geteuid())
	}
	return filepath.Join(r.Dir, r.Unit+".result.json"), nil
}

func (r PreparationResult) Load() ([]byte, error) {
	path, err := r.path()
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() > 32<<10 {
		return nil, errors.New("unsafe saved preparation result")
	}
	raw, err := os.ReadFile(path)
	if err == nil && !json.Valid(raw) {
		return nil, errors.New("invalid saved preparation result")
	}
	return raw, err
}

func (r PreparationResult) Finish(ctx context.Context, read func() ([]byte, error)) ([]byte, error) {
	return r.finish(read, func(unit string) { ResetFailedPreparations(ctx, unit) })
}

func (r PreparationResult) finish(read func() ([]byte, error), reset func(string)) ([]byte, error) {
	raw, err := r.Load()
	if err != nil {
		return nil, err
	}
	if raw == nil {
		raw, err = read()
		if err != nil {
			return nil, err
		}
		if !json.Valid(raw) {
			return nil, errors.New("invalid preparation result")
		}
		path, err := r.path()
		if err != nil {
			return nil, err
		}
		if err := savePreparationResult(path, raw); err != nil {
			return nil, err
		}
		// Read the authoritative result if another observer published first.
		raw, err = r.Load()
		if err != nil || raw == nil {
			return nil, errors.Join(errors.New("preparation result unavailable"), err)
		}
	}
	dir, err := os.Open(r.Dir)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	if err := dir.Sync(); err != nil {
		return nil, err
	}
	reset(r.Unit + ".service")
	return raw, nil
}

func savePreparationResult(path string, raw []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".prepare-result-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := tmp.Write(raw); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), path); !errors.Is(err, os.ErrExist) {
		return err
	}
	return nil
}

// ResetFailedPreparations accepts only exact integration-admin unit names.
func ResetFailedPreparations(ctx context.Context, units ...string) {
	if len(units) == 0 {
		return
	}
	for _, unit := range units {
		if !adminUnitName.MatchString(unit) {
			return
		}
	}
	child, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resetFailedPreparations(child, units...)
}

func resetFailedPreparations(ctx context.Context, units ...string) {
	cmd := exec.CommandContext(ctx, systemctlPath, append([]string{"reset-failed", "--quiet"}, units...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	_ = cmd.Run()
}

// adminUnitRetention is how long a failed integration-admin unit stays as
// polling evidence; afterwards nobody polls it and it only kept
// `systemctl --failed` and MOTD red (MCP-107).
const adminUnitRetention = time.Hour

var adminUnitName = regexp.MustCompile(`^mcpshka-integration-admin-[a-f0-9]{32}\.service$`)

// staleAdminUnits selects failed admin units that entered the inactive state
// before the retention window. Unknown timestamps are kept.
func staleAdminUnits(failed map[string]time.Time, now time.Time) []string {
	var out []string
	for unit, at := range failed {
		if adminUnitName.MatchString(unit) && !at.IsZero() && now.Sub(at) > adminUnitRetention {
			out = append(out, unit)
		}
	}
	sort.Strings(out)
	return out
}

// ResetStalePreparationUnits clears abandoned legacy preparation failures.
func ResetStalePreparationUnits(ctx context.Context, now time.Time) {
	child, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	env := []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	list := exec.CommandContext(child, systemctlPath, "list-units", "--failed", "--plain", "--no-legend", "--no-pager", "mcpshka-integration-admin-*")
	list.Env = env
	raw, err := list.Output()
	if err != nil {
		return
	}
	failed := map[string]time.Time{}
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(line); len(f) > 0 && adminUnitName.MatchString(f[0]) && len(failed) < 32 {
			show := exec.CommandContext(child, systemctlPath, "show", "-p", "InactiveEnterTimestamp", "--value", "--timestamp=unix", f[0])
			show.Env = env
			ts, err := show.Output()
			var at time.Time
			if sec, perr := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(string(ts)), "@"), 10, 64); err == nil && perr == nil && sec > 0 {
				at = time.Unix(sec, 0)
			}
			failed[f[0]] = at
		}
	}
	if units := staleAdminUnits(failed, now); len(units) > 0 {
		resetFailedPreparations(child, units...)
	}
}
