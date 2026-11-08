package filesystem

import "path/filepath"

// CanCreateIn reports whether a new entry directly in dir would pass the
// write policy (allowed roots, protected paths); nothing is created.
func (s *Service) CanCreateIn(dir string) error {
	_, err := s.policy.ResolveForWrite(filepath.Join(dir, ".mcpshka-write-probe"))
	return err
}
