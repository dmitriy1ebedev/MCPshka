package statestore

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Active selects one authority. A bad marker/database never falls back to JSON.
func Active(root string) (*DB, error) {
	marker, err := os.ReadFile(filepath.Join(root, "state.mode"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil || strings.TrimSpace(string(marker)) != "sqlite-v1" {
		return nil, errors.New("invalid state authority marker")
	}
	file := filepath.Join(root, "state.db")
	if _, err := os.Lstat(file); err != nil {
		return nil, errors.New("active state database missing")
	}
	return Open(file)
}

func (db *DB) Put(key string, payload []byte) error {
	if !validKey(key) || len(payload) > maxRecord {
		return errors.New("state record rejected")
	}
	columns, values := "path,payload,sha256", text(key)+","+blob(payload)+","+text(checksum(payload))
	set := "payload=excluded.payload,sha256=excluded.sha256"
	if db.version == 2 {
		columns += ",size_bytes"
		values += "," + strconv.Itoa(len(payload))
		set += ",size_bytes=excluded.size_bytes"
	}
	stmt := "INSERT INTO records (" + columns + ") VALUES (" + values + ") ON CONFLICT(path) DO UPDATE SET " + set + ";"
	_, err := db.run(stmt)
	// An upsert of the full payload is idempotent: a TIMEOUT or BUSY leaves
	// the commit uncertain, so read it back and, if absent, write again
	// instead of surfacing UNKNOWN (0.27.0 R-4; 07.12 BUILD_FENCING receipt).
	for attempt := 0; attempt < 3 && uncertainWrite(err); attempt++ {
		time.Sleep(time.Duration(200*(attempt+1)) * time.Millisecond)
		if got, getErr := db.Get(key); getErr == nil && bytes.Equal(got, payload) {
			return nil
		}
		_, err = db.run(stmt)
	}
	return err
}

func uncertainWrite(err error) bool {
	return err != nil && (errors.Is(err, errSQLiteBusy) || strings.HasPrefix(err.Error(), "SQLite state TIMEOUT"))
}
