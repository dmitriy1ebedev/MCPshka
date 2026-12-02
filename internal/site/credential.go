package site

import (
	"os"
	"path/filepath"
)

// Credential reads a systemd credential by its mcpshka.* ID before using the legacy file.
// An empty fallback is useful for callers with other legacy configuration.
func Credential(name, fallback string) ([]byte, error) {
	if dir := os.Getenv("CREDENTIALS_DIRECTORY"); dir != "" && filepath.Base(name) == name {
		if raw, err := os.ReadFile(filepath.Join(dir, "mcpshka."+name)); err == nil {
			return raw, nil
		}
	}
	if fallback == "" {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(fallback)
}
