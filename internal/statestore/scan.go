package statestore

import (
	"encoding/hex"
	"errors"
	"strings"
)

// Scan amortizes CLI startup for recovery while retaining a bounded page.
func (db *DB) Scan(prefix string, visit func(string, []byte) error) error {
	if prefix != "" && !validKey(strings.TrimSuffix(prefix, "/")) {
		return errors.New("invalid prefix")
	}
	cursor := ""
	count := 0
	for {
		out, err := db.run("SELECT hex(path)||'|'||hex(payload)||'|'||sha256 FROM records WHERE substr(path,1,length(" + text(prefix) + "))=" + text(prefix) + " AND path>" + text(cursor) + " ORDER BY path LIMIT 32;")
		if err != nil {
			return err
		}
		lines := strings.Fields(string(out))
		if len(lines) == 0 {
			return nil
		}
		for _, line := range lines {
			count++
			if count > 10000 {
				return errors.New("state scan budget exceeded")
			}
			parts := strings.Split(line, "|")
			if len(parts) != 3 {
				return errors.New("invalid state scan record")
			}
			key, err := hex.DecodeString(parts[0])
			if err != nil || !validKey(string(key)) {
				return errors.New("invalid state scan key")
			}
			payload, err := hex.DecodeString(parts[1])
			if err != nil || len(payload) > maxRecord || checksum(payload) != parts[2] {
				return errors.New("state scan checksum mismatch")
			}
			if err := visit(string(key), payload); err != nil {
				return err
			}
			cursor = string(key)
		}
		if len(lines) < 32 {
			return nil
		}
	}
}
