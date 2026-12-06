package capabilities

import (
	"sort"
	"strings"
)

// NameFragment returns up to three registered names that contain the goal
// written as a name fragment ("ha entity" → ha_entity_*), shortest first.
// Short or many-word goals are left to lexical scoring.
func NameFragment(goal string, names []string) []string {
	words := strings.Fields(strings.ToLower(strings.TrimSpace(goal)))
	if len(words) == 0 || len(words) > 3 {
		return nil
	}
	frag := strings.Join(words, "_")
	if len(frag) < 4 {
		return nil
	}
	var out []string
	for _, name := range names {
		if strings.Contains(name, frag) {
			out = append(out, name)
		}
	}
	if len(out) > 3 {
		// Too broad ("project"): lexical scoring ranks better.
		return nil
	}
	sort.SliceStable(out, func(a, b int) bool {
		pa, pb := strings.HasPrefix(out[a], frag), strings.HasPrefix(out[b], frag)
		if pa != pb {
			return pa
		}
		return len(out[a]) < len(out[b])
	})
	return out
}
