package issues

import "regexp"

const DefaultPath = "/var/lib/mcpshka/issues/issues.json"

var jobReference = regexp.MustCompile("job:([A-Za-z0-9_-]+)")

func (s *Store) KeepJobReferences(refs map[string]bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	all, err := s.load()
	if err != nil {
		return err
	}
	add := func(text string) {
		for _, match := range jobReference.FindAllStringSubmatch(text, -1) {
			refs[match[1]] = true
		}
	}
	for _, i := range all {
		add(i.Body)
		add(i.StatusNote)
		if i.Acceptance != nil {
			add(i.Acceptance.Evidence)
		}
		for _, event := range i.History {
			add(event.Note)
		}
	}
	return nil
}
