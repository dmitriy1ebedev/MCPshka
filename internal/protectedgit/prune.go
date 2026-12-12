package protectedgit

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"time"
)

// ReceiptDir holds one loose ref per finished integration (sha256 of its
// execution id). Nothing ever removed them: 150 accumulated by 0.26.0.
const ReceiptDir = "refs/mcpshka/integration"

// PruneReceipts removes integration receipts that can no longer prove
// anything (0.27.0 R-2): the commit they name is no branch head any more
// (observe already answers HOLD for them) and they are older than olderThan.
// The newest keep receipts always stay. A no-effect proof never relies on a
// missing receipt alone: it also needs the effect journal to be absent, so
// pruning cannot turn a published integration into FAILED. The caller holds
// the store's integration lock. Returns how many receipts were removed.
func PruneReceipts(ctx context.Context, commonDir string, keep int, olderThan time.Duration) (int, error) {
	root, err := os.OpenRoot(commonDir)
	if err != nil {
		return 0, ErrHold
	}
	defer root.Close()
	heads := map[string]bool{}
	if err := readLooseRefs(root, "refs/heads", func(_ string, commit string, _ time.Time) { heads[commit] = true }); err != nil {
		return 0, err
	}
	if len(heads) == 0 {
		return 0, ErrHold // no readable branch head: prove nothing, remove nothing
	}
	type receipt struct {
		name, commit string
		at           time.Time
	}
	var all []receipt
	if err := readLooseRefs(root, ReceiptDir, func(name, commit string, at time.Time) { all = append(all, receipt{name, commit, at}) }); err != nil {
		return 0, err
	}
	sort.Slice(all, func(i, j int) bool { return all[i].at.After(all[j].at) })
	removed := 0
	for i, r := range all {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		if i < keep || heads[r.commit] || time.Since(r.at) < olderThan {
			continue
		}
		if err := root.Remove(path.Join(ReceiptDir, r.name)); err != nil {
			return removed, ErrHold
		}
		removed++
	}
	if removed > 0 {
		if dir, err := root.Open(ReceiptDir); err == nil {
			syncErr := dir.Sync()
			dir.Close()
			if syncErr != nil {
				return removed, ErrHold
			}
		}
	}
	return removed, nil
}

// readLooseRefs calls fn for each regular 41-byte loose ref directly in dir.
// A missing dir has no refs; anything else unexpected is HOLD.
func readLooseRefs(root *os.Root, dir string, fn func(name, commit string, at time.Time)) error {
	d, err := root.Open(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return ErrHold
	}
	entries, err := d.ReadDir(4096)
	d.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		return ErrHold
	}
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue // nested ref namespaces are not receipts or plain heads
		}
		info, err := e.Info()
		if err != nil || info.Size() != 41 {
			return ErrHold
		}
		raw, err := root.ReadFile(path.Join(dir, e.Name()))
		commit := strings.TrimSuffix(string(raw), "\n")
		if err != nil || len(commit) != 40 || strings.Trim(commit, "0123456789abcdef") != "" {
			return ErrHold
		}
		fn(e.Name(), commit, info.ModTime())
	}
	return nil
}
