package mcpserver

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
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
	const want = "c89bde91a4ff155bfd25911331bfffeeca72638fb0163c58451bbf4708fd690b"
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != want {
		t.Fatalf("catalog or mutation contracts changed: got %s want %s", got, want)
	}
}
