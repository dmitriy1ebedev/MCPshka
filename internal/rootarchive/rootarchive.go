// Package rootarchive moves one pinned root-owned directory aside exactly
// once: the inventory (names, bytes, owner, mode) is checked before and after
// a RENAME_NOREPLACE, and each phase leaves a create-once event record, so a
// lost reply is reconciled from the records instead of replayed. The broker
// keeps the authority (Face ID window, grants); this is the mechanics.
package rootarchive

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"mcpshka/internal/releaseapplystatus"
	"mcpshka/internal/rootstate"
	"mcpshka/internal/strictjson"
)

// Pin is one expected file of the archived directory.
type Pin struct {
	Name   string
	SHA256 string
	Mode   os.FileMode
}

// Spec names the directory, where it goes and what it must contain.
type Spec struct {
	Scope, Root, Source, Destination string
	UID                              uint32
	Files                            []Pin
}

// Digest binds records to this exact Spec.
func (s Spec) Digest() string { raw, _ := json.Marshal(s); return shaHex(raw) }

// ID is the archive intent of one session, owner and scope.
func ID(session, owner, scope string) string {
	raw, _ := json.Marshal([]string{session, owner, scope})
	return shaHex(raw)[:32]
}

// Directory accepts only a real 0700 directory owned by uid.
func Directory(path string, uid uint32) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path || info.Mode() != os.ModeDir|0700 || !ok || st.Uid != uid {
		return errors.New("unsafe archive directory: HOLD")
	}
	return nil
}

func (s Spec) inventory(path string) error {
	if err := Directory(path, s.UID); err != nil {
		return err
	}
	entries, err := os.ReadDir(path)
	if err != nil {
		return err
	}
	if len(entries) != len(s.Files) {
		return errors.New("archive inventory changed: HOLD")
	}
	for _, pin := range s.Files {
		name := filepath.Join(path, pin.Name)
		raw, info, err := releaseapplystatus.ReadProtected(name)
		if err != nil {
			return err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != s.UID || st.Nlink != 1 || info.Mode() != pin.Mode || len(raw) == 0 || len(raw) >= 16384 || shaHex(raw) != pin.SHA256 {
			return errors.New("archive bytes, owner or mode changed: HOLD")
		}
		after, err := os.Lstat(name)
		if err != nil {
			return err
		}
		last, ok := after.Sys().(*syscall.Stat_t)
		if !ok || !os.SameFile(info, after) || info.Size() != after.Size() || info.Mode() != after.Mode() || info.ModTime() != after.ModTime() || st.Ctim != last.Ctim {
			return errors.New("archive file changed while inspected: HOLD")
		}
	}
	return nil
}

func exists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	return err == nil, err
}

// Observe reports SOURCE_VERIFIED or ARCHIVED_VERIFIED; anything else is a HOLD.
func (s Spec) Observe() (string, error) {
	for _, parent := range []string{filepath.Dir(s.Source), filepath.Dir(s.Destination)} {
		if err := Directory(parent, s.UID); err != nil {
			return "", err
		}
	}
	source, err := exists(s.Source)
	if err != nil {
		return "", err
	}
	destination, err := exists(s.Destination)
	if err != nil {
		return "", err
	}
	if source == destination {
		return "", errors.New("archive source/destination conflict: HOLD")
	}
	path, state := s.Source, "SOURCE_VERIFIED"
	if destination {
		path, state = s.Destination, "ARCHIVED_VERIFIED"
	}
	if err := s.inventory(path); err != nil {
		return "", err
	}
	return state, nil
}

// Move archives a SOURCE_VERIFIED directory and confirms the effect.
func (s Spec) Move() error {
	state, err := s.Observe()
	if err != nil {
		return err
	}
	if state != "SOURCE_VERIFIED" {
		return errors.New("archive effect already observed; do not replay")
	}
	if err := unix.Renameat2(unix.AT_FDCWD, s.Source, unix.AT_FDCWD, s.Destination, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	for _, path := range []string{s.Source, s.Destination} {
		if err := rootstate.SyncParent(path); err != nil {
			return err
		}
	}
	state, err = s.Observe()
	if err != nil {
		return err
	}
	if state != "ARCHIVED_VERIFIED" {
		return errors.New("archive effect unconfirmed: UNKNOWN")
	}
	return nil
}

// Record is one phase event of an archive intent.
type Record struct {
	Schema        string `json:"schema"`
	ID            string `json:"id"`
	Scope         string `json:"scope"`
	Session       string `json:"session_id"`
	Owner         string `json:"owner"`
	Generation    int64  `json:"generation"`
	CatalogSHA256 string `json:"catalog_sha256"`
	Phase         string `json:"phase"`
	InitialState  string `json:"initial_state"`
	At            string `json:"at"`
	Effect        string `json:"effect"`
}

// Phases in order; a record of a later phase needs the earlier ones.
var Phases = []string{"PREPARED", "DISPATCHED", "RUNNING", "HELD", "VERIFIED"}

func (s Spec) eventPath(id, phase string) string {
	return filepath.Join(s.Root, "archive-"+id+"-"+phase+".json")
}

// Validate checks a record's binding to this Spec.
func (s Spec) Validate(r Record) error {
	known := false
	for _, phase := range Phases {
		known = known || r.Phase == phase
	}
	at, err := time.Parse(time.RFC3339Nano, r.At)
	if !known || r.Schema != "mcpshka.archive/v1" || !validHex(r.Session, 32) || !safeOwner(r.Owner) || r.Owner == "local-stdio" || r.Scope != s.Scope || r.ID != ID(r.Session, r.Owner, r.Scope) || r.CatalogSHA256 != s.Digest() || r.Generation <= 0 || r.Generation >= 1<<53 || (r.InitialState != "SOURCE_VERIFIED" && r.InitialState != "ARCHIVED_VERIFIED") || err != nil || at.IsZero() {
		return errors.New("archive record binding changed: HOLD")
	}
	if (r.Phase != "VERIFIED" && r.Effect != "") || (r.Phase == "VERIFIED" && r.Effect != "archive_move_verified" && r.Effect != "observed_existing_archive" && r.Effect != "archive_effect_reconciled") {
		return errors.New("archive effect attribution invalid: HOLD")
	}
	return nil
}

// Event writes the record of r.Phase once (create, never replace).
func (s Spec) Event(r Record) error {
	r.At = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.Validate(r); err != nil {
		return err
	}
	if err := Directory(s.Root, s.UID); err != nil {
		return err
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(s.Root, ".archive-event-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(append(raw, '\n')); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	path := s.eventPath(r.ID, r.Phase)
	if err := unix.Renameat2(unix.AT_FDCWD, f.Name(), unix.AT_FDCWD, path, unix.RENAME_NOREPLACE); err != nil {
		return err
	}
	return rootstate.SyncParent(path)
}

// Load returns the latest phase of an intent; os.ErrNotExist when none.
func (s Spec) Load(id string) (Record, error) {
	var latest Record
	if !validHex(id, 32) {
		return latest, errors.New("invalid archive identity")
	}
	if err := Directory(s.Root, s.UID); err != nil {
		return latest, err
	}
	dispatched := false
	for i, phase := range Phases {
		raw, info, err := releaseapplystatus.ReadProtected(s.eventPath(id, phase))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return latest, err
		}
		st, ok := info.Sys().(*syscall.Stat_t)
		if !ok || st.Uid != s.UID || st.Nlink != 1 || info.Mode() != 0600 {
			return latest, errors.New("unsafe archive event: HOLD")
		}
		var r Record
		if err := strictjson.DecodeUnique(raw, &r, 11); err != nil {
			return latest, err
		}
		if err := s.Validate(r); err != nil {
			return latest, err
		}
		if r.ID != id || r.Phase != phase || (i > 0 && latest.ID == "") || (i > 1 && !dispatched) {
			return latest, errors.New("archive event chain incomplete: HOLD")
		}
		if latest.ID != "" && (latest.Session != r.Session || latest.Owner != r.Owner || latest.Generation != r.Generation || latest.InitialState != r.InitialState) {
			return latest, errors.New("archive event authority changed: HOLD")
		}
		dispatched = dispatched || phase == "DISPATCHED"
		latest = r
	}
	if latest.ID == "" {
		return latest, os.ErrNotExist
	}
	return latest, nil
}

func shaHex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

func validHex(v string, length int) bool {
	if len(v) != length {
		return false
	}
	for _, c := range v {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// safeOwner: printable ASCII without spaces, 1–160 bytes (the broker's rule).
func safeOwner(owner string) bool {
	if len(owner) < 1 || len(owner) > 160 {
		return false
	}
	for _, r := range owner {
		if r < 33 || r > 126 {
			return false
		}
	}
	return true
}
