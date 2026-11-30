package site

import (
	"os"
	"path/filepath"
)

// Credential reads a secret the systemd way (R10 step 3): the unit imports
// /etc/credstore/mcpshka.* (ImportCredential=mcpshka.*, never env or argv)
// and the service finds it in $CREDENTIALS_DIRECTORY/mcpshka.<name>. Until a
// secret moves there, its old private file is read.
func Credential(name, fallback string) ([]byte, error) {
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" && filepath.Base(name) == name {
		if raw, err := os.ReadFile(filepath.Join(dir, "mcpshka."+name)); err == nil {
			return raw, nil
		}
	}
	return os.ReadFile(fallback)
}
