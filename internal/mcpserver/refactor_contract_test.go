package mcpserver

import (
	"crypto/sha256"
	"encoding/json"
	"testing"
)

func TestRefactorCatalogIdentity(t *testing.T) {
	c := catalogClient(t, nil)
	raw, err := json.Marshal(struct {
		Tools     any
		Mutations any
	}{catalogTools(t, c), mutationContracts})
	if err != nil {
		t.Fatal(err)
	}
	t.Fatalf("baseline catalog and mutation contracts SHA256: %x", sha256.Sum256(raw))
}
