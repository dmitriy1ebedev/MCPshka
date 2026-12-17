package releasecleanup

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"mcpshka/internal/candidateimage"
	"mcpshka/internal/failure"
	"mcpshka/internal/permitrecord"
	"mcpshka/internal/releaseprep"
	"mcpshka/internal/statestore"
)

// olderManifestContract are readManifest refusals of a trusted, decodable
// manifest whose runs or source no longer match the current rules.
// Ownership, encoding and identity failures still stop the pass.
var olderManifestContract = map[string]bool{
	"MANIFEST_SOURCE_INVALID": true, "MANIFEST_TEST_PACKAGE_INVALID": true, "MANIFEST_RECIPE_PACKAGE_INVALID": true,
	"MANIFEST_MODULE_PACKAGE_INVALID": true, "MANIFEST_CI_PACKAGE_INVALID": true, "MANIFEST_CANARY_SOURCE_INVALID": true,
	"MANIFEST_RELEASE_SOURCE_INVALID": true, "MANIFEST_RELEASE_RUN_INVALID": true, "MANIFEST_TEST_RUN_INVALID": true,
	"MANIFEST_MODULE_RUN_INVALID": true, "MANIFEST_CI_RUN_INVALID": true, "MANIFEST_RECIPE_RUN_INVALID": true,
	"MANIFEST_CI_PROFILE_INVALID": true, "MANIFEST_CANARY_PROFILE_INVALID": true,
}

type ReleaseCleanupItem struct {
	Bytes      int64  `json:"bytes"`
	Path       string `json:"path"`
	Action     string `json:"action"`
	Reason     string `json:"reason"`
	identity   os.FileInfo
	digest     string
	permit     *permitrecord.Snapshot
	orphanID   string
	orphanRoot string
	authority  string
	uid        uint32
	ciScratch  bool
	legacyProc string
}
type ReleaseCleanupPlan struct {
	StorageState     string               `json:"storage_state,omitempty"`
	StorageReason    string               `json:"storage_reason,omitempty"`
	Remaining        int                  `json:"remaining"`
	State            string               `json:"state,omitempty"`
	Reason           string               `json:"reason,omitempty"`
	NextRun          string               `json:"next_run,omitempty"`
	CapturedAt       time.Time            `json:"captured_at"`
	Current          string               `json:"current"`
	KeepVersions     int                  `json:"keep_versions"`
	Rollback         string               `json:"rollback"`
	Items            []ReleaseCleanupItem `json:"items"`
	Deleted          int                  `json:"deleted"`
	DeletedBytes     int64                `json:"deleted_bytes"`
	WouldDelete      int                  `json:"would_delete"`
	WouldDeleteBytes int64                `json:"would_delete_bytes"`
	DryRun           bool                 `json:"dry_run"`
	Skipped          int                  `json:"skipped"`
	history          cleanupHistory
}
type cleanupHistory struct {
	Releases     map[string]Upgrade   `json:"releases,omitempty"`
	KeepVersions int                  `json:"keep_versions,omitempty"`
	Images       map[string]bool      `json:"images"`
	Builds       map[string]string    `json:"builds"`
	Operations   map[string]string    `json:"operations"`
	Times        map[string]time.Time `json:"times"`
}

const defaultKeepVersions = 3

const cleanupHistoryKey = "executor/cleanup/history.json"

var cleanupVersion = regexp.MustCompile(`^0\.[0-9]{1,4}\.[0-9]{1,6}$`)
var cleanupBinary = regexp.MustCompile(`^mcpshka(?:-broker)?-(0\.[0-9]{1,4}\.[0-9]{1,6})(?:\.[0-9a-f]{12})?(?:\.candidate)?(?:\.ci-receipt\.json|\.release-plan\.json|\.manifest\.json|\.deploy-request(?:\.json)?)?$`)

// Maintain regenerates and applies a plan under the shared deployment lock.
func Maintain(ctx context.Context, db *statestore.DB, layout Layout, apply bool) (ReleaseCleanupPlan, error) {
	var plan ReleaseCleanupPlan
	c := newCleaner(db)
	err := candidateimage.WithDeploymentLock(ctx, func() error {
		var err error
		plan, err = c.planReleaseCleanup(ctx, layout)
		plan.DryRun = !apply
		if err != nil {
			return err
		}
		for i, item := range plan.Items {
			if item.Action != "delete" {
				continue
			}
			// Count individual files without an unbounded preview walk of trees.
			if info, e := os.Lstat(item.Path); e == nil && info.Mode().IsRegular() {
				plan.Items[i].Bytes = info.Size()
			}
			plan.WouldDelete++
			plan.WouldDeleteBytes += plan.Items[i].Bytes
		}
		if !apply {
			return nil
		}
		raw, err := json.Marshal(plan.history)
		if err != nil {
			return err
		}
		if err := c.db.Put(cleanupHistoryKey, raw); err != nil {
			return err
		}
		return c.applyReleaseCleanupPlan(ctx, &plan, time.Now)
	})
	if ctx.Err() != nil {
		plan.partial(ctx.Err().Error())
		return plan, nil
	}
	return plan, err
}

// Partial reports an interrupted sweep before storage could be opened.
func Partial(reason string) ReleaseCleanupPlan {
	var plan ReleaseCleanupPlan
	plan.partial(reason)
	return plan
}

func (p *ReleaseCleanupPlan) partial(reason string) {
	p.State, p.Reason, p.NextRun = "PARTIAL", reason, "next hourly host cleanup run"
}

// One sweep runs under the worker's 60 s deadline: a time budget instead
// of 8 items (01.12: 114 obsolete items took 14 hourly runs).
const (
	runBudget         = 40 * time.Second
	maxDeletesPerRun  = 256
	maxDirWalkEntries = 100000
)

func dirBytes(path string) int64 {
	var total int64
	entries := 0
	filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if entries >= maxDirWalkEntries {
			return filepath.SkipAll
		}
		entries++
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.Mode().IsRegular() {
			total += info.Size()
		}
		return nil
	})
	return total
}

func (c *cleaner) applyReleaseCleanupPlan(ctx context.Context, plan *ReleaseCleanupPlan, now func() time.Time) error {
	start := now()
	plan.State, plan.Remaining = "COMPLETE", 0
	for _, item := range plan.Items {
		if item.Action == "delete" {
			plan.Remaining++
		}
	}
	for index, item := range plan.Items {
		if item.Action != "delete" {
			continue
		}
		if ctx.Err() != nil {
			plan.partial(ctx.Err().Error())
			return nil
		}
		if now().Sub(start) >= runBudget {
			for _, pending := range plan.Items[index:] {
				if pending.Action == "delete" {
					plan.partial("per-run cleanup budget reached")
					break
				}
			}
			break
		}
		if plan.Deleted >= maxDeletesPerRun {
			for _, pending := range plan.Items[index:] {
				if pending.Action == "delete" {
					plan.partial("per-run cleanup budget reached")
					break
				}
			}
			break
		}
		if item.Bytes == 0 {
			if info, err := os.Lstat(item.Path); err == nil && info.IsDir() && (info.Mode()&os.ModeSymlink) == 0 {
				item.Bytes = dirBytes(item.Path)
				plan.Items[index].Bytes = item.Bytes
			}
		}
		itemCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := c.removeReleaseCleanupItem(itemCtx, item)
		expired := itemCtx.Err() != nil
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				plan.partial(ctx.Err().Error())
				return nil
			}
			if expired || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrBatchPending) {
				plan.partial("target cleanup pending: " + item.Path + ": " + err.Error())
			} else {
				plan.Remaining--
			}
			plan.Skipped++
			plan.Items[index].Action = "keep"
			plan.Items[index].Reason = "unsafe, changed or incomplete; preserved for next run: " + err.Error()
			continue
		}
		plan.Remaining--
		plan.Deleted++
		plan.DeletedBytes += item.Bytes
	}
	return nil
}

func (c *cleaner) revalidateCleanupItem(ctx context.Context, item ReleaseCleanupItem) error {
	fresh, err := os.Lstat(item.Path)
	if err != nil {
		return err
	}
	if item.identity == nil || !os.SameFile(item.identity, fresh) || item.identity.Mode() != fresh.Mode() || item.identity.Size() != fresh.Size() {
		return errors.New("target identity changed")
	}
	old, ok := item.identity.Sys().(*syscall.Stat_t)
	now, valid := fresh.Sys().(*syscall.Stat_t)
	if !ok || !valid || old.Ctim != now.Ctim || old.Uid != now.Uid || old.Gid != now.Gid || old.Nlink != now.Nlink {
		return errors.New("target metadata changed")
	}
	if item.digest != "" {
		digest, err := candidateimage.ProtectedImageHash(ctx, item.Path, now.Uid)
		if err != nil {
			return err
		}
		if digest != item.digest {
			return errors.New("target image changed")
		}
	}
	if item.permit != nil {
		raw, err := c.db.GetContext(ctx, permitrecord.Key(item.permit.Pin))
		if err != nil {
			return err
		}
		var snapshot permitrecord.Snapshot
		if json.Unmarshal(raw, &snapshot) != nil || snapshot.Pin != item.permit.Pin || snapshot.State != "FENCED" || snapshot.Revision != item.permit.Revision {
			return errors.New("target permit changed")
		}
	}
	return nil
}

func (c *cleaner) planReleaseCleanup(ctx context.Context, layout Layout) (ReleaseCleanupPlan, error) {
	plan := ReleaseCleanupPlan{CapturedAt: time.Now().UTC()}
	image, err := candidateimage.ProtectedImageHash(ctx, layout.Installed, layout.UID)
	if err != nil {
		return plan, err
	}
	entries, err := os.ReadDir(layout.Bin)
	if err != nil || len(entries) > 8192 {
		return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_BIN_UNAVAILABLE", "cleanup.planReleaseCleanup", "release binary directory unavailable or too many entries", err)
	}
	history := cleanupHistory{Images: map[string]bool{}, Builds: map[string]string{}, Operations: map[string]string{}, Times: map[string]time.Time{}}
	raw, e := c.db.GetContext(ctx, cleanupHistoryKey)
	if e == nil {
		if json.Unmarshal(raw, &history) != nil || history.Images == nil || history.Builds == nil || history.Operations == nil || history.Times == nil {
			return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_HISTORY_INVALID", "cleanup.planReleaseCleanup", "cleanup history record invalid", nil)
		}
	} else if !errors.Is(e, os.ErrNotExist) {
		return plan, e
	}
	if history.Releases == nil {
		history.Releases = map[string]Upgrade{}
	}
	if len(history.Releases) > 8192 || history.KeepVersions < 0 || history.KeepVersions > 100 {
		return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_HISTORY_INVALID", "cleanup.planReleaseCleanup", "release history exceeds policy bounds", nil)
	}
	seenUpgrades := map[string]bool{}
	trustedPlans := map[string]bool{}
	upgrades := []Upgrade{}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), "mcpshka-coordinated-release-") || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(layout.Bin, entry.Name())
		raw, err := releaseprep.ReadLocalFile(path, 16384, layout.UID)
		if err != nil {
			// Releases up to 0.1.148 were staged by the service user: such a
			// plan is not evidence, but it must not stop the whole sweep
			// (BUG-20261024-89). Unknown files are kept.
			plan.Items = append(plan.Items, ReleaseCleanupItem{Path: path, Action: "keep", Reason: "untrusted release plan (owner or type); not evidence"})
			continue
		}
		var u Upgrade
		if json.Unmarshal(raw, &u) != nil || !validCleanupUpgrade(u) || entry.Name() != "mcpshka-coordinated-release-"+u.Version+".json" {
			return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_RELEASE_PLAN_INVALID", "cleanup.planReleaseCleanup", "release plan fields invalid", nil)
		}
		trustedPlans[path] = true
		u.State = history.Operations[u.Operation]
		u.At = history.Times[u.Operation]
		journal := filepath.Join(layout.Authority, "coordinated-upgrades", u.Operation)
		events, e := os.ReadDir(journal)
		if e != nil && !os.IsNotExist(e) {
			return plan, e
		}
		if len(events) > 128 {
			return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_JOURNAL_LIMIT", "cleanup.planReleaseCleanup", "release journal exceeds entry limit", nil)
		}
		for i := len(events) - 1; i >= 0; i-- {
			if !strings.HasSuffix(events[i].Name(), ".json") {
				continue
			}
			raw, e := releaseprep.ReadLocalFile(filepath.Join(journal, events[i].Name()), 2048, layout.UID)
			if e != nil {
				return plan, e
			}
			var ev struct {
				State string `json:"state"`
			}
			if json.Unmarshal(raw, &ev) != nil {
				return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_EVENT_INVALID", "cleanup.planReleaseCleanup", "release journal event invalid", nil)
			}
			st, e := events[i].Info()
			if e != nil {
				return plan, e
			}
			u.State, u.At = ev.State, st.ModTime()
			break
		}
		if u.State == "SUCCEEDED" || u.State == "ROLLED_BACK" {
			history.Operations[u.Operation] = u.State
			history.Times[u.Operation] = u.At
			history.Releases[u.Operation] = u
		}
		upgrades = append(upgrades, u)
		seenUpgrades[u.Operation] = true
	}
	for operation, u := range history.Releases {
		if seenUpgrades[operation] {
			continue
		}
		u.State, u.At = history.Operations[operation], history.Times[operation]
		if !validCleanupUpgrade(u) || u.Operation != operation || u.At.IsZero() ||
			(u.State != "SUCCEEDED" && u.State != "ROLLED_BACK") {
			return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_HISTORY_INVALID", "cleanup.planReleaseCleanup", "completed release history is invalid", nil)
		}
		upgrades = append(upgrades, u)
	}
	sort.Slice(upgrades, func(i, j int) bool { return upgrades[i].At.After(upgrades[j].At) })
	var current *Upgrade
	for i := range upgrades {
		if upgrades[i].State == "SUCCEEDED" && upgrades[i].Image == image {
			current = &upgrades[i]
			break
		}
	}
	if current == nil {
		return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_INSTALLED_JOURNAL_MISSING", "cleanup.planReleaseCleanup", "installed release has no successful paired journal", nil)
	}
	broker, err := candidateimage.ProtectedImageHash(ctx, layout.InstalledBroker, layout.UID)
	if err != nil || broker != current.Broker {
		return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_BROKER_MISMATCH", "cleanup.planReleaseCleanup", "installed broker differs from paired journal", err)
	}
	for name, want := range map[string]string{"controller.previous": current.Previous, "broker.previous": current.PreviousBroker} {
		got, err := candidateimage.ProtectedImageHash(ctx, filepath.Join(layout.Authority, "coordinated-upgrades", current.Operation, name), layout.UID)
		if err != nil || got != want {
			return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_ROLLBACK_UNAVAILABLE", "cleanup.planReleaseCleanup", "rollback image unavailable", err)
		}
	}
	plan.Current, plan.Rollback = current.Version, current.CurrentVersion
	retain := layout.KeepVersions
	if retain == 0 {
		retain = max(history.KeepVersions, defaultKeepVersions)
	}
	plan.KeepVersions, history.KeepVersions = retain, retain
	obsolete := ObsoleteVersions(upgrades, plan.Current, plan.Rollback, retain)
	// Preserve installation knowledge when obsolete journals and plans go away.
	installed := history.Images
	for _, u := range upgrades {
		if u.State == "SUCCEEDED" {
			installed[u.Image] = true
			installed[u.Previous] = true
		}
	}
	// The applying worker saves installation/receipt knowledge before removal.
	appliedTrees := map[string]bool{}
	protectedTrees := map[string]bool{}
	retainedImages := map[string]bool{image: true, current.Previous: true}
	for _, upgrade := range upgrades {
		if upgrade.State == "SUCCEEDED" && commitPattern.MatchString(upgrade.Tree) {
			appliedTrees[upgrade.Tree] = true
		}
		if !obsolete[upgrade.Version] {
			retainedImages[upgrade.Image] = true
			if commitPattern.MatchString(upgrade.Tree) {
				protectedTrees[upgrade.Tree] = true
			}
		}
	}
	treePermits := map[string]bool{}
	manifests := map[string]string{}
	snapshots := map[string]permitrecord.Snapshot{}
	unknownManifests := map[string]bool{}
	releaseEvidence := map[string]*permitrecord.SourceSnapshot{}
	builds := []Build{}
	for after := ""; ; {
		keys, e := c.db.ListPage(ctx, permitrecord.Prefix, after, 128)
		if e != nil {
			return plan, e
		}
		if len(keys) == 0 {
			break
		}
		for _, permitKey := range keys {
			raw, e := c.db.GetContext(ctx, permitKey)
			if e != nil {
				return plan, e
			}
			var s permitrecord.Snapshot
			if json.Unmarshal(raw, &s) != nil || !permitrecord.ValidPin(s.Pin) || permitKey != permitrecord.Key(s.Pin) {
				return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_PERMIT_INVALID", "cleanup.planReleaseCleanup", "permit record or key invalid", nil)
			}
			snapshots[s.Pin.PermitID] = s
			m, e := layout.ReadManifest(s.Pin.PermitID)
			if e != nil {
				// Administrative permits have no execution manifest. Keep their data;
				// a corrupt existing manifest still stops the whole destructive pass.
				if _, statErr := os.Lstat(filepath.Join(layout.Authority, s.Pin.PermitID+".manifest.json")); os.IsNotExist(statErr) {
					unknownManifests[s.Pin.PermitID] = true
					continue
				}
				// A trusted manifest that only fails today's stricter run/source
				// rules was sealed under an older contract: keep its permit's
				// data and go on (24.11: one module-test manifest stopped every
				// hourly pass and 2 GB of workspaces piled up).
				if d := failure.Details(e); d != nil && olderManifestContract[d.Code] {
					unknownManifests[s.Pin.PermitID] = true
					plan.Items = append(plan.Items, ReleaseCleanupItem{Path: filepath.Join(layout.Authority, s.Pin.PermitID+".manifest.json"), Action: "keep", Reason: "manifest sealed under an older contract (" + d.Code + "): permit data kept"})
					continue
				}
				return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_MANIFEST_INVALID", "cleanup.planReleaseCleanup", "existing execution manifest invalid", e)
			}
			if m.Pin != s.Pin {
				return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_MANIFEST_PIN_MISMATCH", "cleanup.planReleaseCleanup", "manifest pin differs from permit", nil)
			}
			if m.Source == nil {
				continue
			}
			manifests[s.Pin.PermitID] = m.Source.Commit
			if m.Purpose == CIEvidencePurpose || m.Purpose == ModuleTestPurpose {
				releaseEvidence[s.Pin.PermitID] = m.Source
			}
			if protectedTrees[m.Source.Tree] {
				treePermits[s.Pin.PermitID] = true
			}
			if m.Purpose == LocalReleasePurpose && !(s.State == "FENCED" && s.Result != nil && s.Result.State != "SUCCEEDED") {
				b := Build{Permit: s.Pin.PermitID, Commit: m.Source.Commit, Tree: m.Source.Tree, Image: history.Builds[s.Pin.PermitID]}
				receipt := filepath.Join(layout.Authority, "release-artifacts", s.Pin.PermitID, "receipt.json")
				raw, e := releaseprep.ReadLocalFile(receipt, 8192, layout.UID)
				if e == nil {
					var r releaseprep.LocalReceipt
					if json.Unmarshal(raw, &r) != nil || r.BuildPermit != b.Permit || r.SourceSHA != b.Commit {
						return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_RECEIPT_MISMATCH", "cleanup.planReleaseCleanup", "build receipt source or permit mismatch", nil)
					}
					b.Image = r.BinarySHA
					b.Broker = r.BrokerSHA
					history.Builds[b.Permit] = b.Image
				} else if !os.IsNotExist(e) {
					return plan, e
				}
				builds = append(builds, b)
			}
		}
		after = keys[len(keys)-1]
		if len(snapshots) > 8192 {
			return plan, failure.Hold(failure.FencedUnknown, "CLEANUP_PERMITS_LIMIT", "cleanup.planReleaseCleanup", "cleanup permit scan exceeds limit", nil)
		}
	}
	keep := ProtectedPermits(builds, manifests, installed, retainedImages)
	pendingCommits := map[string]bool{}
	for _, build := range builds {
		if !appliedTrees[build.Tree] {
			keep[build.Permit] = true
			pendingCommits[build.Commit] = true
		}
	}
	for id, commit := range manifests {
		if pendingCommits[commit] {
			keep[id] = true
		}
	}
	// CI evidence can be sealed before its build exists. Unknown release
	// trees/commits are future dependencies, never disposable fenced history.
	appliedCommits := map[string]bool{}
	for _, build := range builds {
		if installed[build.Image] {
			appliedCommits[build.Commit] = true
		}
	}
	for id, source := range releaseEvidence {
		if !appliedCommits[source.Commit] && !appliedTrees[source.Tree] {
			keep[id] = true
		}
	}
	for id := range unknownManifests {
		keep[id] = true
	}
	for id := range treePermits {
		keep[id] = true
	}
	// Pending candidate paths and uninstalled controllers pin their whole
	// companion family, independently of the version named by the pending plan.
	protectedPaths := map[string]bool{}
	for _, upgrade := range upgrades {
		if upgrade.State != "SUCCEEDED" && upgrade.State != "ROLLED_BACK" {
			protectedPaths[filepath.Clean(upgrade.ControllerCandidate)] = true
			protectedPaths[filepath.Clean(upgrade.BrokerCandidate)] = true
		}
	}
	protectedImages := map[string]bool{}
	for _, build := range builds {
		if keep[build.Permit] && (!appliedTrees[build.Tree] || !installed[build.Image]) {
			protectedImages[build.Image] = true
			retainedImages[build.Image] = true
		}
	}

	binaryHashes := map[string]string{}
	add := func(path string, safe bool, reason string) {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return
		}
		action := "keep"
		if safe {
			action = "delete"
		}
		item := ReleaseCleanupItem{Path: path, Action: action, Reason: reason, identity: info, digest: binaryHashes[path]}
		id := filepath.Base(path)
		if filepath.Dir(path) == layout.Parts {
			id, _, _ = strings.Cut(id, "-")
		}
		id = strings.TrimSuffix(id, ".lock")
		if snapshot, ok := snapshots[id]; ok {
			item.permit, item.authority, item.uid = &snapshot, layout.Authority, layout.UID
		}
		plan.Items = append(plan.Items, item)
	}
	if err := planLegacyModules(ctx, &plan, layout.LegacyModuleRoots, layout.CandidateUID, "/proc"); err != nil {
		return plan, err
	}
	if err := planCIScratch(ctx, &plan, layout.CIScratch, layout.UID); err != nil {
		return plan, err
	}
	for _, dir := range []string{"release-artifacts", "workspaces"} {
		parent := filepath.Join(layout.Authority, dir)
		files, e := os.ReadDir(parent)
		if e != nil && !os.IsNotExist(e) {
			return plan, e
		}
		for _, f := range files {
			id := f.Name()
			s, known := snapshots[id]
			path := filepath.Join(parent, id)
			safe := known && s.State == "FENCED" && !keep[id] && lockAvailable(layout, id)
			reason := "only fenced permits outside current, rollback and uninstalled release dependencies"
			if !known {
				safe = c.orphanCleanupSafe(ctx, layout, id, path, protectedTrees, retainedImages, installed, current)
				reason = "orphan retained: age, lock or release evidence not eligible"
				if safe {
					reason = "orphan older than 24h with free lock, outside protected releases; evidence retained"
				}
			}
			targets := []string{path}
			if dir == "release-artifacts" && safe {
				// The receipt stays at its original path; only bulky payload is removed.
				targets = nil
				add(filepath.Join(path, "receipt.json"), false, "release receipt retained as evidence")
				children, err := os.ReadDir(path)
				if err != nil {
					return plan, err
				}
				for _, child := range children {
					if child.Name() != "receipt.json" {
						targets = append(targets, filepath.Join(path, child.Name()))
					}
				}
			}
			for _, target := range targets {
				before := len(plan.Items)
				add(target, safe, reason)
				if len(plan.Items) == before {
					continue
				}
				item := &plan.Items[len(plan.Items)-1]
				if known {
					item.permit, item.authority, item.uid = &s, layout.Authority, layout.UID
				} else if safe {
					item.orphanID, item.orphanRoot, item.authority, item.uid = id, path, layout.Authority, layout.UID
				}
			}
		}
	}
	// A pending rebuild can reuse an installed version number. Protect its
	// whole family so receipts/plans survive together with the pinned image.
	for _, entry := range entries {
		match := cleanupBinary.FindStringSubmatch(entry.Name())
		if match == nil || !obsolete[match[1]] || strings.HasSuffix(entry.Name(), ".json") || strings.HasSuffix(entry.Name(), ".deploy-request") {
			continue
		}
		path := filepath.Join(layout.Bin, entry.Name())
		digest, err := cleanupBinImageHash(ctx, path, layout, upgrades)
		binaryHashes[path] = digest
		if err != nil || protectedImages[digest] || protectedPaths[path] {
			delete(obsolete, match[1])
		}
	}
	for _, u := range upgrades {
		if obsolete[u.Version] {
			add(filepath.Join(layout.Authority, "coordinated-upgrades", u.Operation), true, "completed operation outside retained versions")
			add(filepath.Join(layout.Home, "mcpshka-upgrade-"+u.Version), true, "obsolete installed release staging")
		}
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		match := cleanupBinary.FindStringSubmatch(entry.Name())
		if match == nil {
			continue
		}
		path := filepath.Join(layout.Bin, entry.Name())
		safe := obsolete[match[1]] && match[1] != plan.Current && match[1] != plan.Rollback
		if safe && !strings.HasSuffix(path, ".json") && !strings.HasSuffix(path, ".deploy-request") {
			digest := binaryHashes[path]
			safe = digest != "" && !protectedImages[digest]
		}
		add(path, safe, "obsolete installed release image; installed and pending image hashes protected")
	}
	// Remove the version index last so revalidation still sees earlier files.
	for _, u := range upgrades {
		path := filepath.Join(layout.Bin, "mcpshka-coordinated-release-"+u.Version+".json")
		if obsolete[u.Version] && trustedPlans[path] {
			add(path, true, "obsolete completed release plan; history persisted")
		}
	}
	if err := c.planPermitRemainders(ctx, &plan, layout, snapshots, protectedTrees, retainedImages, installed, current, add); err != nil {
		return plan, err
	}
	parts, e := os.ReadDir(layout.Parts)
	if e != nil && !os.IsNotExist(e) {
		return plan, e
	}
	for _, p := range parts {
		if !p.Type().IsRegular() {
			continue
		}
		id, _, ok := strings.Cut(p.Name(), "-")
		if !ok || !permitrecord.ValidID(id) || !(strings.HasSuffix(p.Name(), ".part") || strings.HasSuffix(p.Name(), ".done")) {
			continue
		}
		s, known := snapshots[id]
		add(filepath.Join(layout.Parts, p.Name()), known && s.State == "FENCED" && !keep[id], "foreign fenced permit transfer remainder")
	}
	plan.history = history
	return plan, nil
}
