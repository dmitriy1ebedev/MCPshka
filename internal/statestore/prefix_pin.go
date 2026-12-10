package statestore

import (
	"errors"
	"strings"
)

// PrefixPin lets a compare-and-swap reject changes to the records observed
// during admission, including writes from a separate SQLite process.
type PrefixPin struct {
	file, prefix, snapshot string
}

func (db *DB) PinPrefix(prefix string) (PrefixPin, error) {
	if prefix == "" || !validKey(strings.TrimSuffix(prefix, "/")) {
		return PrefixPin{}, errors.New("invalid state prefix")
	}
	raw, err := db.run(prefixSnapshotSQL(prefix) + ";")
	if err != nil {
		return PrefixPin{}, err
	}
	return PrefixPin{file: db.file, prefix: prefix, snapshot: strings.TrimSuffix(string(raw), "\n")}, nil
}

func prefixSnapshotSQL(prefix string) string {
	return "SELECT COALESCE(group_concat(record, ','), '') FROM (SELECT hex(path)||':'||sha256 AS record FROM records WHERE " +
		prefixWhere(prefix) + " ORDER BY path)"
}
