package statestore

import (
	"errors"
	"strconv"
)

// DeleteWithJournal commits a pinned deletion and its immutable recovery proof
// in the same transaction. A stale pin or occupied journal key changes neither.
func (db *DB) DeleteWithJournal(key string, expected []byte, journalKey string, journal []byte) (bool, error) {
	if !validKey(key) || !validKey(journalKey) || key == journalKey || len(expected) > maxRecord || len(journal) > maxRecord {
		return false, errors.New("state record rejected")
	}
	columns := "path,payload,sha256"
	values := text(journalKey) + "," + blob(journal) + "," + text(checksum(journal))
	if db.version == 2 {
		columns += ",size_bytes"
		values += "," + strconv.Itoa(len(journal))
	}
	match := "path=" + text(key) + " AND payload=" + blob(expected) + " AND sha256=" + text(checksum(expected))
	return db.changed("BEGIN IMMEDIATE; INSERT OR IGNORE INTO records (" + columns + ") SELECT " + values + " WHERE EXISTS (SELECT 1 FROM records WHERE " + match + "); DELETE FROM records WHERE " + match + " AND changes()=1; COMMIT;")
}
