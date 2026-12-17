package knowledge

import (
	"context"
	"errors"

	"mcpshka/internal/statestore"
)

const CIMatrixID = "ci-failure-matrix-mcpshka"

// CIMatrixPreflight intentionally exposes no prose, paths, or secrets from
// memory. Presence is advisory and does not change policy or CI evidence.
type CIMatrixPreflight struct {
	State    string
	Revision uint64
}

func ReadCIMatrixForDispatch(ctx context.Context, db *statestore.DB) CIMatrixPreflight {
	if db == nil {
		return CIMatrixPreflight{State: "unavailable"}
	}
	records, _, err := (&Store{db: db}).loadContext(ctx)
	if err != nil {
		return CIMatrixPreflight{State: "unavailable"}
	}
	record, ok := records[CIMatrixID]
	if !ok {
		return CIMatrixPreflight{State: "missing"}
	}
	return ciMatrixPreflight(record)
}

func ciMatrixPreflight(record Record) CIMatrixPreflight {
	if err := validCIMatrix(record); err != nil {
		return CIMatrixPreflight{State: "inapplicable"}
	}
	return CIMatrixPreflight{State: "loaded", Revision: record.Revision}
}

func validCIMatrix(record Record) error {
	if record.Kind != "development_policy" || record.Scope != "/root/repos/mcpshka" || record.Revision == 0 ||
		(record.State != "" && record.State != "active") {
		return errors.New("CI matrix is not an active project policy")
	}
	for _, key := range []string{"workflow", "code_fail", "provider", "provenance", "schema_and_version", "install"} {
		field, ok := record.Fields[key]
		if !ok || field.Secret {
			return errors.New("CI matrix categories are missing or private")
		}
	}
	return nil
}
