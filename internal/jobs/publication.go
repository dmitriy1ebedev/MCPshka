package jobs

import (
	"crypto/sha256"
	"encoding/hex"
)

// PublicationID is stable across a lost job admission response, and scoped
// to the owner and original retry key.
func PublicationID(owner, key string) string {
	h := sha256.Sum256([]byte("opencore_publish\x00" + owner + "\x00" + key))
	return "opencore-" + hex.EncodeToString(h[:16])
}

const PublicationUnknownExit = 75
