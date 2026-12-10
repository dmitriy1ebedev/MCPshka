package haconfig

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// BackupDir holds export lists and entity names as they were before a change.
var BackupDir = "/var/lib/mcpshka/ha-backups"

var exportMutation sync.Mutex

// Device types users control, and the sensors worth exporting.
var (
	controllable  = map[string]bool{"light": true, "switch": true, "cover": true, "climate": true, "fan": true, "lock": true, "valve": true}
	usefulSensors = map[string]bool{"temperature": true, "humidity": true, "door": true, "window": true, "opening": true, "motion": true, "occupancy": true, "moisture": true, "smoke": true, "co2": true}
)

// Wanted reports whether a Zigbee2MQTT entity belongs in voice/HomeKit export:
// controllable devices and useful sensors, never config/diagnostic, disabled
// or hidden entities (firmware, settings, link quality...).
func Wanted(r Row) bool {
	if !r.Zigbee || r.Category != "" || r.Disabled || r.Hidden {
		return false
	}
	domain, _, _ := strings.Cut(r.Entity, ".")
	if controllable[domain] {
		return true
	}
	return (domain == "sensor" || domain == "binary_sensor") && usefulSensors[r.DeviceClass]
}

type ExposureReplacement struct {
	From string `json:"from" jsonschema:"existing exported entity to remove"`
	To   string `json:"to" jsonschema:"existing enabled entity to export instead"`
}

// planReplacement changes exactly one member of every explicitly selected list.
func planReplacement(in Inventory, targets, only []string, r ExposureReplacement) (SyncPlan, error) {
	var p SyncPlan
	const hint = "replacement can change client accessory IDs and break existing scenes; list rollback cannot restore client-side associations"
	var from, to *Row
	for i := range in.Rows {
		row := &in.Rows[i]
		if row.Entity == r.From {
			from = row
		}
		if row.Entity == r.To {
			to = row
		}
	}
	a, _, aOK := strings.Cut(r.From, ".")
	b, _, bOK := strings.Cut(r.To, ".")
	if from == nil || to == nil || !aOK || !bOK || a == "" || a != b || r.From == r.To ||
		to.Disabled || to.Hidden || to.Category != "" {
		return p, errors.New("replacement requires distinct existing same-domain entities and an enabled visible destination")
	}
	if len(only) != 0 || len(targets) == 0 || len(targets) != len(uniqueSorted(targets)) {
		return p, errors.New("replacement requires explicit unique export entry IDs and no additive entities")
	}
	before := map[string][]string{}
	for _, id := range uniqueSorted(targets) {
		i := slices.IndexFunc(in.Exports, func(ex Export) bool { return ex.EntryID == id })
		if i < 0 {
			return p, fmt.Errorf("unknown or unloaded export entry %q", id)
		}
		ex := in.Exports[i]
		if _, ok := Routes[ex.Domain]; ex.Error != "" || !ok {
			return p, fmt.Errorf("unreadable export entry %q", id)
		}
		if !slices.Contains(ex.Entities, r.From) || slices.Contains(ex.Entities, r.To) {
			return p, fmt.Errorf("export entry %q must contain only the old member of the pair", id)
		}
		before[id] = uniqueSorted(ex.Entities)
		p.Targets = append(p.Targets, TargetPlan{
			EntryID: id, Domain: ex.Domain, Title: ex.Title, Keep: len(before[id]) - 1,
			Add: []string{r.To}, Remove: []string{r.From},
		})
	}
	p.Warnings = []string{hint}
	raw, _ := json.Marshal(struct {
		Mode       string
		Pair       ExposureReplacement
		Targets    []TargetPlan
		Before     map[string][]string
		Identities [4]string
	}{"ha-exposure-replacement-v1", r, p.Targets, before, [4]string{from.Platform, from.DeviceID, to.Platform, to.DeviceID}})
	p.Digest = digest(raw)
	return p, nil
}

type TargetPlan struct {
	EntryID string   `json:"entry_id"`
	Title   string   `json:"title"`
	Domain  string   `json:"domain"`
	Add     []string `json:"add"`
	Remove  []string `json:"remove,omitempty"`
	Keep    int      `json:"keep"`
	// Stale lists exported entities Home Assistant no longer has (renamed or
	// removed devices): reported, never removed automatically.
	Stale []string `json:"stale,omitempty"`
}

type SyncPlan struct {
	Targets  []TargetPlan `json:"targets"`
	Warnings []string     `json:"warnings,omitempty"`
	Digest   string       `json:"digest"`
}

// Plan adds wanted Zigbee entities missing from each target; existing
// entries are kept untouched, so a second run adds nothing (no duplicates).
// Plan adds missing entities to each target: by default every Wanted
// Zigbee entity; with only set, exactly those entities (the owner's choice,
// they must exist in Home Assistant) and nothing else.
func Plan(in Inventory, targets, only []string, replace ...ExposureReplacement) (SyncPlan, error) {
	if len(replace) == 1 {
		return planReplacement(in, targets, only, replace[0])
	}
	var p SyncPlan
	if len(replace) > 1 {
		return p, errors.New("only one replacement is allowed")
	}
	known := map[string]bool{}
	for _, r := range in.Rows {
		known[r.Entity] = true
	}
	for _, e := range only {
		if !known[e] {
			return p, fmt.Errorf("%s is not an entity of this Home Assistant", e)
		}
	}
	for _, ex := range in.Exports {
		if len(targets) > 0 && !slices.Contains(targets, ex.EntryID) && !slices.Contains(targets, ex.Domain) {
			continue
		}
		if ex.Error != "" {
			// Only an entry named by its id must be readable; a domain target
			// (homekit) skips YAML-managed or single-accessory bridges of that
			// domain instead of refusing the whole plan.
			if !slices.Contains(targets, ex.EntryID) {
				p.Warnings = append(p.Warnings, ex.Title+": skipped — "+ex.Error)
				continue
			}
			return p, fmt.Errorf("cannot read %s: %s", ex.Title, ex.Error)
		}
		tp := TargetPlan{EntryID: ex.EntryID, Title: ex.Title, Domain: ex.Domain, Add: []string{}, Keep: len(ex.Entities)}
		for _, r := range in.Rows {
			pick := Wanted(r)
			if len(only) > 0 {
				pick = slices.Contains(only, r.Entity)
			}
			if pick && !slices.Contains(ex.Entities, r.Entity) {
				tp.Add = append(tp.Add, r.Entity)
			}
		}
		for _, e := range ex.Entities {
			if !known[e] {
				tp.Stale = append(tp.Stale, e)
			}
		}
		p.Targets = append(p.Targets, tp)
	}
	// A smart bulb behind a wall switch: switching the switch off makes the
	// light unavailable, so flag rooms with both.
	rooms := map[string][2]bool{}
	for _, r := range in.Rows {
		if !Wanted(r) || r.Area == "" {
			continue
		}
		v := rooms[r.Area]
		v[0] = v[0] || strings.HasPrefix(r.Entity, "light.")
		v[1] = v[1] || strings.HasPrefix(r.Entity, "switch.")
		rooms[r.Area] = v
	}
	for room, v := range rooms {
		if v[0] && v[1] {
			p.Warnings = append(p.Warnings, room+": has both a Zigbee switch and a light — check the switch does not cut the light's power")
		}
	}
	slices.Sort(p.Warnings)
	// The digest also covers each target's current list: a same-size swap
	// of existing entries after review makes a stale plan refuse.
	existing := map[string][]string{}
	for _, ex := range in.Exports {
		for _, t := range p.Targets {
			if t.EntryID == ex.EntryID {
				existing[ex.EntryID] = uniqueSorted(ex.Entities)
			}
		}
	}
	raw, _ := json.Marshal(struct {
		Targets  []TargetPlan        `json:"targets"`
		Existing map[string][]string `json:"existing"`
	}{p.Targets, existing})
	p.Digest = digest(raw)
	return p, nil
}

type Backup struct {
	At       time.Time           `json:"at"`
	Exports  map[string][]string `json:"exports"`
	Expected map[string][]string `json:"expected,omitempty"`
	Path     string              `json:"path"`
}

func saveBackup(b Backup) (string, error) {
	if err := os.MkdirAll(BackupDir, 0o700); err != nil {
		return "", err
	}
	b.Path = filepath.Join(BackupDir, "exports-"+b.At.Format("20060102-150405.000")+".json")
	raw, _ := json.MarshalIndent(b, "", " ")
	return b.Path, os.WriteFile(b.Path, raw, 0o600)
}

type ApplyResult struct {
	Backup          string              `json:"backup"`
	Applied         []TargetPlan        `json:"applied"`
	Verified        map[string]bool     `json:"verified"`
	Restored        map[string][]string `json:"restored,omitempty"`
	Error           string              `json:"error,omitempty"`
	RollbackPending []string            `json:"rollback_pending,omitempty"`
}

// Apply backs up every target list, adds exactly the planned entities and
// re-reads each list to verify; any failure restores all targets from the
// backup. The plan digest must match a fresh plan, so a stale plan never runs.
func Apply(ctx context.Context, api API, digestWant string, targets, only []string, replace ...ExposureReplacement) (ApplyResult, error) {
	exportMutation.Lock()
	defer exportMutation.Unlock()
	var res ApplyResult
	in, err := Load(ctx, api)
	if err != nil {
		return res, err
	}
	p, err := Plan(in, targets, only, replace...)
	if err != nil {
		return res, err
	}
	if p.Digest != digestWant {
		return res, errors.New("plan changed since review: run plan again")
	}
	// Back up only the planned targets: a later restore must never rewrite
	// exports this apply did not select (Alice when only HomeKit is chosen).
	b := Backup{At: time.Now().UTC(), Exports: map[string][]string{}}
	for _, ex := range in.Exports {
		for _, t := range p.Targets {
			if ex.Error == "" && t.EntryID == ex.EntryID {
				b.Exports[ex.EntryID] = ex.Entities
			}
		}
	}
	if len(replace) != 0 {
		b.Expected = map[string][]string{}
		for _, t := range p.Targets {
			b.Expected[t.EntryID] = desiredList(b.Exports[t.EntryID], t)
		}
	}
	if res.Backup, err = saveBackup(b); err != nil {
		return res, err
	}
	res.Verified = map[string]bool{}
	fail := func(e error) (ApplyResult, error) {
		res.Error = e.Error()
		res.Restored = map[string][]string{}
		recoverCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 25*time.Second)
		defer cancel()
		for i := len(res.Applied) - 1; i >= 0; i-- {
			t := res.Applied[i]
			before := b.Exports[t.EntryID]
			r := Routes[t.Domain]
			if len(t.Remove) != 0 {
				current, err := ReadExport(recoverCtx, api, t.EntryID, r)
				if err != nil {
					res.RollbackPending = append(res.RollbackPending, t.EntryID)
					continue
				}
				if slices.Equal(uniqueSorted(current), uniqueSorted(before)) {
					res.Restored[t.EntryID] = before
					continue
				}
				// Do not clobber an unrelated edit made after the operation.
				if _, err := setExportChecked(recoverCtx, api, t.EntryID, r, desiredList(before, t), before); err != nil {
					res.RollbackPending = append(res.RollbackPending, t.EntryID)
					continue
				}
			} else if _, err := SetExport(recoverCtx, api, t.EntryID, r, before); err != nil {
				res.RollbackPending = append(res.RollbackPending, t.EntryID)
				continue
			}
			got, err := ReadExport(recoverCtx, api, t.EntryID, r)
			if err == nil && slices.Equal(uniqueSorted(got), uniqueSorted(before)) {
				res.Restored[t.EntryID] = before
			} else {
				res.RollbackPending = append(res.RollbackPending, t.EntryID)
			}
		}
		if len(replace) != 0 {
			return res, fmt.Errorf("%w (backup: %s; rollback pending: %v)", e, res.Backup, res.RollbackPending)
		}
		return res, e
	}
	for _, t := range p.Targets {
		if len(t.Add) == 0 {
			continue
		}
		before := b.Exports[t.EntryID]
		want := desiredList(before, t)
		res.Applied = append(res.Applied, t)
		var writeErr error
		if len(t.Remove) != 0 {
			_, writeErr = setExportChecked(ctx, api, t.EntryID, Routes[t.Domain], before, want)
		} else {
			_, writeErr = SetExport(ctx, api, t.EntryID, Routes[t.Domain], want)
		}
		if writeErr != nil {
			if errors.Is(writeErr, errExportChanged) {
				res.Applied = res.Applied[:len(res.Applied)-1]
			}
			return fail(writeErr)
		}
		got, err := ReadExport(ctx, api, t.EntryID, Routes[t.Domain])
		if err != nil || !slices.Equal(uniqueSorted(got), uniqueSorted(want)) {
			return fail(fmt.Errorf("%s did not keep the new list", t.Title))
		}
		res.Verified[t.EntryID] = true
	}
	return res, nil
}

func desiredList(before []string, t TargetPlan) []string {
	want := slices.DeleteFunc(slices.Clone(before), func(e string) bool { return slices.Contains(t.Remove, e) })
	return uniqueSorted(append(want, t.Add...))
}

// Restore puts every export list of a backup file back.
func Restore(ctx context.Context, api API, path string) (map[string][]string, error) {
	exportMutation.Lock()
	defer exportMutation.Unlock()
	if filepath.Dir(path) != BackupDir {
		return nil, errors.New("backup must be one of " + BackupDir)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var b Backup
	if json.Unmarshal(raw, &b) != nil {
		return nil, errors.New("backup unreadable")
	}
	entries, err := ConfigEntries(ctx, api)
	if err != nil {
		return nil, err
	}
	done := map[string][]string{}
	for _, e := range entries {
		list, ok := b.Exports[e.EntryID]
		if !ok {
			continue
		}
		r, ok := Routes[e.Domain]
		if !ok {
			return done, fmt.Errorf("unsupported restore entry %q", e.EntryID)
		}
		if expected, guarded := b.Expected[e.EntryID]; guarded {
			current, err := ReadExport(ctx, api, e.EntryID, r)
			if err != nil {
				return done, err
			}
			if !slices.Equal(uniqueSorted(current), uniqueSorted(list)) {
				if _, err := setExportChecked(ctx, api, e.EntryID, r, expected, list); err != nil {
					return done, err
				}
				got, err := ReadExport(ctx, api, e.EntryID, r)
				if err != nil || !slices.Equal(uniqueSorted(got), uniqueSorted(list)) {
					return done, fmt.Errorf("restore not verified for entry %q", e.EntryID)
				}
			}
		} else if _, err := SetExport(ctx, api, e.EntryID, r, list); err != nil {
			return done, err
		}
		done[e.EntryID] = list
	}
	if len(b.Expected) != 0 && len(done) != len(b.Expected) {
		return done, errors.New("one or more exact backup targets could not be restored")
	}
	return done, nil
}

type EntityChange struct {
	Entity string  `json:"entity_id"`
	Name   *string `json:"name,omitempty"`
	AreaID *string `json:"area_id,omitempty"`
	// Remove deletes a stale registry entry (MCP-340). Only an entity whose
	// integration no longer provides it is removed: a live one would come back.
	Remove bool `json:"remove,omitempty"`
}

// UpdateEntity renames an entity or moves it to an area without changing its
// entity_id; it returns the previous values for rollback and verifies the
// registry afterwards.
func UpdateEntity(ctx context.Context, api API, c EntityChange) (before EntityChange, err error) {
	if c.Remove {
		return removeEntity(ctx, api, c)
	}
	res, err := api.WS(ctx, map[string]any{"type": "config/entity_registry/get", "entity_id": c.Entity})
	if err != nil {
		return before, err
	}
	var cur struct {
		Name   *string `json:"name"`
		AreaID *string `json:"area_id"`
	}
	if json.Unmarshal(res[0], &cur) != nil {
		return before, errors.New("entity registry entry unreadable")
	}
	before = EntityChange{Entity: c.Entity, Name: cur.Name, AreaID: cur.AreaID}
	cmd := map[string]any{"type": "config/entity_registry/update", "entity_id": c.Entity}
	// An empty value resets to the integration's default (null in HA).
	for k, v := range map[string]*string{"name": c.Name, "area_id": c.AreaID} {
		if v != nil {
			cmd[k] = any(*v)
			if *v == "" {
				cmd[k] = nil
			}
		}
	}
	if _, err = api.WS(ctx, cmd); err != nil {
		return before, err
	}
	res, err = api.WS(ctx, map[string]any{"type": "config/entity_registry/get", "entity_id": c.Entity})
	if err != nil || json.Unmarshal(res[0], &cur) != nil {
		return before, errors.New("could not verify the change")
	}
	if (c.Name != nil && str(cur.Name) != *c.Name) || (c.AreaID != nil && str(cur.AreaID) != *c.AreaID) {
		return before, errors.New("registry did not keep the change")
	}
	return before, nil
}

// removeEntity deletes a stale entity from the registry and verifies it is
// gone. A live entity (state other than unavailable/unknown) is refused: the
// integration would recreate it, so the device or integration must go first.
func removeEntity(ctx context.Context, api API, c EntityChange) (before EntityChange, err error) {
	if c.Name != nil || c.AreaID != nil {
		return before, errors.New("remove takes only entity_id")
	}
	res, err := api.WS(ctx, map[string]any{"type": "config/entity_registry/get", "entity_id": c.Entity})
	if err != nil {
		return before, err
	}
	var cur struct {
		Name   *string `json:"name"`
		AreaID *string `json:"area_id"`
	}
	if json.Unmarshal(res[0], &cur) != nil {
		return before, errors.New("entity registry entry unreadable")
	}
	before = EntityChange{Entity: c.Entity, Name: cur.Name, AreaID: cur.AreaID}
	var st struct {
		State      string         `json:"state"`
		Attributes map[string]any `json:"attributes"`
	}
	if err := api.REST(ctx, "GET", "/api/states/"+c.Entity, nil, &st); err == nil && st.State != "" &&
		st.State != "unavailable" && st.State != "unknown" && st.Attributes["restored"] != true {
		return before, fmt.Errorf("%s is live (state %q): its integration would recreate it; remove the device or integration instead", c.Entity, st.State)
	}
	if _, err = api.WS(ctx, map[string]any{"type": "config/entity_registry/remove", "entity_id": c.Entity}); err != nil {
		return before, err
	}
	if _, err = api.WS(ctx, map[string]any{"type": "config/entity_registry/get", "entity_id": c.Entity}); err == nil {
		return before, errors.New("registry still has the entity")
	}
	return before, nil
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
