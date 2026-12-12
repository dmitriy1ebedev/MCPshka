package statestore

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

var errSQLiteBusy = errors.New("SQLite state BUSY")

// SQLite may print SQL or filenames to stderr. Keep only a fixed error class.
type sqliteDiagnostic []byte

func (d *sqliteDiagnostic) Write(p []byte) (int, error) {
	*d = append(*d, p[:min(len(p), 4096-len(*d))]...)
	return len(p), nil
}

func (d sqliteDiagnostic) failure(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("SQLite state TIMEOUT: %w", err)
	}
	for _, line := range strings.Split(string(d), "\n") {
		if strings.HasSuffix(line, "database is locked (5)") ||
			strings.HasSuffix(line, "database table is locked (6)") {
			return errSQLiteBusy
		}
	}
	return errors.New("SQLite state IO: CLI exchange failed")
}
